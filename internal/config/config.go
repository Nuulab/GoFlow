// Package config loads goflow.yaml for the goflow CLI.
//
// Lookup order for the file: the --config path, then ./goflow.yaml (or .yml),
// then $HOME/.goflow/goflow.yaml. Before parsing, ${VAR} and ${VAR:-default}
// references are replaced with environment variables, so secrets can stay out
// of the file. Every key can also be set with a GOFLOW_ environment variable:
// dots and dashes become underscores (api.url → GOFLOW_API_URL).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/viper"
)

// EnvPrefix is the prefix for environment variable overrides.
const EnvPrefix = "GOFLOW"

// FileNames are the config file names searched when no path is given.
var FileNames = []string{"goflow.yaml", "goflow.yml"}

// Aliases maps config keys to extra environment variables that also set them
// (checked after the automatic GOFLOW_<KEY> name). Note that an env var named
// after a section (GOFLOW_REDIS for "redis.*") would shadow the whole section
// in viper, which is why the Redis settings live under "queue".
var Aliases = map[string][]string{
	"api.url":        {"GOFLOW_URL"},
	"queue.redis":    {"GOFLOW_REDIS"},
	"queue.password": {"GOFLOW_REDIS_PASSWORD"},
	"queue.database": {"GOFLOW_REDIS_DATABASE"},
	"server.port":    {"GOFLOW_PORT"},
	"server.mode":    {"GOFLOW_MODE"},
	"llm.provider":   {"GOFLOW_LLM_PROVIDER"},
	"llm.model":      {"GOFLOW_LLM_MODEL"},
}

// Defaults are applied to every viper instance passed to Setup.
var Defaults = map[string]any{
	"api.url":                     "http://localhost:8080",
	"api.timeout":                 "60s",
	"server.port":                 8080,
	"server.mode":                 "all",
	"server.cors.allowed_origins": []string{"*"},
	"worker.concurrency":          5,
	"agent.max_iterations":        10,
	"agent.default_timeout":       "5m",
	"agent.verbose":               false,
	"workflow.persistence":        true,
	"cron.enabled":                true,
	"mcp.enabled":                 true,
	"mcp.mode":                    "gateway",
	"mcp.code_mode":               true,
	"mcp.upstreams_file":          ".goflow/mcp.json",
	"mcp.tools_file":              ".goflow/tools.json",
	"connect.store":               ".goflow/connect.json",
	"workspace.dir":               ".",
}

// Setup configures env handling and defaults on v. Call it before reading a file.
func Setup(v *viper.Viper) {
	v.SetEnvPrefix(EnvPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	v.AutomaticEnv()
	for k, val := range Defaults {
		v.SetDefault(k, val)
	}
	for key, envs := range Aliases {
		// BindEnv(key, names...) checks names in order; keep the canonical
		// GOFLOW_<KEY> first so it wins over the alias.
		canonical := EnvPrefix + "_" + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
		_ = v.BindEnv(append([]string{key, canonical}, envs...)...)
	}
}

// Load finds, expands and reads the config file into v. explicit is the
// --config value ("" to search). It returns the path used, or "" when no file
// was found (not an error unless explicit was set).
func Load(v *viper.Viper, explicit string) (string, error) {
	path := explicit
	if path == "" {
		path = Find()
		if path == "" {
			return "", nil
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	ext := strings.TrimPrefix(filepath.Ext(path), ".")
	if ext == "" || ext == "yml" {
		ext = "yaml"
	}
	v.SetConfigType(ext)
	if err := v.ReadConfig(bytes.NewReader(ExpandEnv(data))); err != nil {
		return "", fmt.Errorf("config: parse %s: %w", path, err)
	}
	if err := Validate(v); err != nil {
		return path, fmt.Errorf("config: %s: %w", path, err)
	}
	return path, nil
}

// Find returns the first config file found in the default locations, or "".
func Find() string {
	dirs := []string{"."}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".goflow"))
	}
	for _, d := range dirs {
		for _, n := range FileNames {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

var envRef = regexp.MustCompile(`\$?\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// ExpandEnv replaces ${VAR} and ${VAR:-default} with environment values.
// Bare $VAR is left alone so values such as bcrypt hashes survive, and
// "$${VAR}" escapes the reference, yielding a literal "${VAR}".
func ExpandEnv(data []byte) []byte {
	return envRef.ReplaceAllFunc(data, func(m []byte) []byte {
		if bytes.HasPrefix(m, []byte("$$")) {
			return m[1:]
		}
		sub := envRef.FindSubmatch(m)
		val, ok := os.LookupEnv(string(sub[1]))
		if (!ok || val == "") && len(sub[2]) > 0 {
			return sub[3]
		}
		return []byte(val)
	})
}

// NormalizeProvider maps provider aliases to the names GoFlow uses:
// "openai", "anthropic" or "gemini". Unknown names are returned lower-cased.
func NormalizeProvider(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "":
		return ""
	case "openai", "gpt":
		return "openai"
	case "anthropic", "claude":
		return "anthropic"
	case "gemini", "google", "googleai", "google-ai":
		return "gemini"
	case "xai", "grok":
		return "xai"
	default:
		return strings.ToLower(strings.TrimSpace(p))
	}
}

// ValidProviders lists accepted llm.provider values.
var ValidProviders = []string{"openai", "anthropic", "claude", "gemini", "google", "ollama", "azure", "bedrock", "openrouter", "responses", "vertex", "groq", "deepseek", "xai", "grok", "mistral", "together", "perplexity", "cohere"}

// ErrUnknownProvider is returned for an llm.provider that isn't supported.
var ErrUnknownProvider = errors.New("unknown llm.provider")

// Validate checks values that would otherwise fail late and confusingly.
func Validate(v *viper.Viper) error {
	if p := v.GetString("llm.provider"); p != "" {
		switch NormalizeProvider(p) {
		case "openai", "anthropic", "gemini", "ollama", "azure", "bedrock", "openrouter", "responses", "vertex", "groq", "deepseek", "xai", "mistral", "together", "perplexity", "cohere":
		default:
			return fmt.Errorf("%w %q (use one of %s)", ErrUnknownProvider, p, strings.Join(ValidProviders, ", "))
		}
	}
	switch m := v.GetString("mcp.mode"); m {
	case "", "gateway", "direct":
	default:
		return fmt.Errorf("mcp.mode must be gateway or direct, got %q", m)
	}
	switch m := v.GetString("server.mode"); m {
	case "", "all", "api", "worker", "scheduler":
	default:
		return fmt.Errorf("server.mode must be all, api, worker or scheduler, got %q", m)
	}
	return nil
}

// SplitList splits a comma-separated list, trimming blanks.
func SplitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// StringList reads a key that may be a YAML list or a comma-separated string
// (as it is when set through an environment variable).
func StringList(v *viper.Viper, key string) []string {
	raw := v.Get(key)
	switch t := raw.(type) {
	case nil:
		return nil
	case string:
		return SplitList(t)
	case []string:
		var out []string
		for _, s := range t {
			out = append(out, SplitList(s)...)
		}
		return out
	case []any:
		var out []string
		for _, s := range t {
			out = append(out, SplitList(fmt.Sprint(s))...)
		}
		return out
	default:
		return SplitList(fmt.Sprint(t))
	}
}
