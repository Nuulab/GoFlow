package sentinel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v3"

	"github.com/nuulab/goflow/pkg/factory/receipt"
)

// FileConfig is the sentinel's own configuration file (JSON or YAML).
// Credentials are never written in it: they are named by environment
// variable (the *_env fields), so they live in the sentinel's own secret
// store and not the factory's.
//
//	interval: 5m
//	status: {url: https://factory.internal/api/progress, token_env: SENTINEL_TOKEN}
//	receipts_dir: /mnt/audit-export/receipts
//	audit_dir: /mnt/audit-export/audit
//	trusted_keys: [{key_id: 9b3e5d7f1a2c4e6b, public_key: "MCowBQYDK2VwAyEA..."}]
//	audit_keys:   [{file: /etc/goflow-sentinel/audit-chain.pub}]
//	state_path: /var/lib/goflow-sentinel/state.json
//	rules: {stale_after: 10m, progress_window: 2h, confirm_ticks: 2, cooldown: 1h}
//	notify:
//	  slack: [{webhook_url_env: SENTINEL_SLACK_WEBHOOK}]
//	  webhooks: [{url: https://pager.internal/hook, secret_env: SENTINEL_HOOK_SECRET}]
type FileConfig struct {
	Interval Duration `json:"interval,omitempty"`
	Status   struct {
		URL      string `json:"url"`
		TokenEnv string `json:"token_env,omitempty"`
		Header   string `json:"header,omitempty"`
	} `json:"status"`
	ReceiptsDir      string     `json:"receipts_dir,omitempty"`
	AuditDir         string     `json:"audit_dir,omitempty"`
	ReceiptDomainTag string     `json:"receipt_domain_tag,omitempty"`
	TrustedKeys      []KeyEntry `json:"trusted_keys,omitempty"`
	AuditKeys        []KeyEntry `json:"audit_keys,omitempty"`
	StatePath        string     `json:"state_path,omitempty"`
	Rules            Rules      `json:"rules"`
	Notify           struct {
		Webhooks []struct {
			URL       string `json:"url,omitempty"`
			URLEnv    string `json:"url_env,omitempty"`
			SecretEnv string `json:"secret_env,omitempty"`
		} `json:"webhooks,omitempty"`
		Slack []struct {
			WebhookURLEnv string `json:"webhook_url_env"`
			Channel       string `json:"channel,omitempty"`
		} `json:"slack,omitempty"`
	} `json:"notify"`
}

// KeyEntry is one trusted public key: inline (PEM or base64) or in a
// file. When KeyID is given it must be the key's own id.
type KeyEntry struct {
	KeyID     string `json:"key_id,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	File      string `json:"file,omitempty"`
}

// LoadConfig reads a config file; .yaml and .yml are YAML, anything else
// JSON. Unknown fields are refused, so a misspelt threshold is an error
// rather than a silently default one.
func LoadConfig(path string) (*FileConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".yaml" || ext == ".yml" {
		var doc any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("sentinel: %s: %w", path, err)
		}
		if raw, err = json.Marshal(doc); err != nil {
			return nil, fmt.Errorf("sentinel: %s: %w", path, err)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var fc FileConfig
	if err := dec.Decode(&fc); err != nil {
		return nil, fmt.Errorf("sentinel: %s: %w", path, err)
	}
	return &fc, nil
}

func keySet(entries []KeyEntry) (receipt.KeySet, error) {
	ks := receipt.KeySet{}
	for i, e := range entries {
		data := []byte(e.PublicKey)
		if e.File != "" {
			var err error
			if data, err = os.ReadFile(e.File); err != nil {
				return nil, err
			}
		}
		pub, err := receipt.ParsePublicKey(data)
		if err != nil {
			return nil, fmt.Errorf("key %d: %w", i, err)
		}
		id := e.KeyID
		if id == "" {
			id = receipt.KeyID(pub)
		}
		if err := ks.Add(id, pub); err != nil {
			return nil, fmt.Errorf("key %d: %w", i, err)
		}
	}
	return ks, nil
}

// Build turns the file into a Config and the tick interval (default 5m).
// getenv reads the named credentials (os.Getenv when nil).
func (fc *FileConfig) Build(getenv func(string) string) (Config, time.Duration, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var cfg Config
	env := func(name, what string) (string, error) {
		if name == "" {
			return "", nil
		}
		v := getenv(name)
		if v == "" {
			return "", fmt.Errorf("sentinel: %s: environment variable %s is empty", what, name)
		}
		return v, nil
	}
	if fc.Status.URL == "" {
		return cfg, 0, errors.New("sentinel: status.url is required")
	}
	token, err := env(fc.Status.TokenEnv, "status token")
	if err != nil {
		return cfg, 0, err
	}
	cfg.Source = &HTTPSource{URL: fc.Status.URL, Token: token, Header: fc.Status.Header}
	if fc.ReceiptsDir != "" {
		cfg.Receipts = DirReceipts{Root: fc.ReceiptsDir}
		if cfg.ReceiptKeys, err = keySet(fc.TrustedKeys); err != nil {
			return cfg, 0, fmt.Errorf("sentinel: trusted_keys: %w", err)
		}
	}
	if fc.AuditDir != "" {
		cfg.Audit = AuditDir{Dir: fc.AuditDir}
		if cfg.AuditKeys, err = keySet(fc.AuditKeys); err != nil {
			return cfg, 0, fmt.Errorf("sentinel: audit_keys: %w", err)
		}
	}
	cfg.ReceiptDomainTag = fc.ReceiptDomainTag
	cfg.Rules = fc.Rules
	cfg.StatePath = fc.StatePath
	var notifiers Multi
	for i, w := range fc.Notify.Webhooks {
		url := w.URL
		if w.URLEnv != "" {
			if url, err = env(w.URLEnv, fmt.Sprintf("webhook %d url", i)); err != nil {
				return cfg, 0, err
			}
		}
		secret, err := env(w.SecretEnv, fmt.Sprintf("webhook %d secret", i))
		if err != nil {
			return cfg, 0, err
		}
		if url == "" {
			return cfg, 0, fmt.Errorf("sentinel: webhook %d has no url", i)
		}
		notifiers = append(notifiers, &Webhook{URL: url, Secret: secret})
	}
	for i, s := range fc.Notify.Slack {
		url, err := env(s.WebhookURLEnv, fmt.Sprintf("slack %d webhook", i))
		if err != nil {
			return cfg, 0, err
		}
		if url == "" {
			return cfg, 0, fmt.Errorf("sentinel: slack %d needs webhook_url_env", i)
		}
		notifiers = append(notifiers, &Slack{WebhookURL: url, Channel: s.Channel})
	}
	if len(notifiers) > 0 {
		cfg.Notifier = notifiers
	}
	interval := time.Duration(fc.Interval)
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	return cfg, interval, nil
}
