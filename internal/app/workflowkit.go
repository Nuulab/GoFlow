package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/nuulab/goflow/pkg/workflowkit"
)

// openWorkflowKit starts the Workflow Kit on the app's engine and cron, with
// workflows and runs under .goflow/workflow-kit.
//
//	GOFLOW_WORKFLOW_KIT=off              disables it
//	GOFLOW_WORKFLOW_KIT_DIR              moves its state (default .goflow/workflow-kit)
//	GOFLOW_WORKFLOW_KIT_SECRET           signs tenant tokens; default: derived from the
//	                                     API key, else a random key kept in the dir
//	GOFLOW_WORKFLOW_KIT_DEMO_ACTIONS=1   registers simulated demo actions
//	GOFLOW_WORKFLOW_KIT_REMOTE_URL /     a remote action endpoint to register at
//	GOFLOW_WORKFLOW_KIT_REMOTE_SECRET    startup (once; kept in the store)
//
// Register Go actions on App.WorkflowKit.Registry() before Run.
func (a *App) openWorkflowKit() (*workflowkit.Kit, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GOFLOW_WORKFLOW_KIT"))) {
	case "off", "none", "disabled", "false", "0":
		return nil, nil
	}
	dir := os.Getenv("GOFLOW_WORKFLOW_KIT_DIR")
	if dir == "" {
		dir = filepath.Join(".goflow", "workflow-kit")
	}
	var store workflowkit.Store
	var err error
	if a.db != nil {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		store, err = workflowkit.NewPostgresStore(context.Background(), *a.db)
	} else {
		store, err = workflowkit.NewFileStore(dir)
	}
	if err != nil {
		return nil, err
	}
	secret, err := a.workflowKitSecret(dir)
	if err != nil {
		return nil, err
	}
	kit, err := workflowkit.New(workflowkit.Config{
		Store:       store,
		Engine:      a.Engine,
		Cron:        a.Cron,
		TokenSecret: secret,
		Logf:        a.log.Printf,
	})
	if err != nil {
		return nil, err
	}
	if on(os.Getenv("GOFLOW_WORKFLOW_KIT_DEMO_ACTIONS")) {
		if err := workflowkit.RegisterDemoActions(kit.Registry()); err != nil {
			return nil, err
		}
	}
	if err := kit.Start(context.Background()); err != nil {
		_ = kit.Close()
		return nil, err
	}
	if url := strings.TrimSpace(os.Getenv("GOFLOW_WORKFLOW_KIT_REMOTE_URL")); url != "" {
		known := false
		if rs, err := kit.Remotes(context.Background()); err == nil {
			for _, r := range rs {
				known = known || r.URL == url
			}
		}
		if !known {
			if _, err := kit.AddRemote(context.Background(), url, os.Getenv("GOFLOW_WORKFLOW_KIT_REMOTE_SECRET")); err != nil {
				a.log.Printf("⚠️  Workflow Kit remote %s: %v", url, err)
			}
		}
	}
	return kit, nil
}

func on(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// workflowKitSecret returns the tenant-token signing key: the configured
// secret, else one derived from the API key (so every replica agrees), else
// a random key persisted in dir (0600).
func (a *App) workflowKitSecret(dir string) ([]byte, error) {
	if s := os.Getenv("GOFLOW_WORKFLOW_KIT_SECRET"); s != "" {
		return []byte(s), nil
	}
	if a.Config.APIKey != "" {
		m := hmac.New(sha256.New, []byte(a.Config.APIKey))
		m.Write([]byte("goflow/workflow-kit/tenant-tokens/v1"))
		return m.Sum(nil), nil
	}
	path := filepath.Join(dir, "token.key")
	if b, err := os.ReadFile(path); err == nil && len(b) >= 64 {
		return hex.DecodeString(strings.TrimSpace(string(b)))
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}
