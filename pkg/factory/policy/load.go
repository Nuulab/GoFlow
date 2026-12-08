package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// Conventional rule directories inside a repository: defaults ship in
// factory/policy, a project's tighten-only overlays in .factory/policy.
const (
	DefaultsDir = "factory/policy"
	OverlayDir  = ".factory/policy"
)

// ParseRules parses a defaults file. name's extension picks the format:
// .yaml or .yml for YAML, anything else JSON. The document is either a list
// of rules or {"rules": [...]}. Unknown fields are refused.
func ParseRules(name string, data []byte) ([]Rule, error) {
	var out []Rule
	return out, parseDoc(name, data, &out)
}

// ParseOverlay parses an overlay file (same shapes as ParseRules).
func ParseOverlay(name string, data []byte) ([]OverlayRule, error) {
	var out []OverlayRule
	return out, parseDoc(name, data, &out)
}

func parseDoc[T any](name string, data []byte, out *[]T) error {
	raw := data
	if ext := strings.ToLower(path.Ext(name)); ext == ".yaml" || ext == ".yml" {
		var doc any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("policy: %s: %w", name, err)
		}
		j, err := json.Marshal(doc)
		if err != nil {
			return fmt.Errorf("policy: %s: %w", name, err)
		}
		raw = j
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] == '{' {
		var wrap struct {
			Rules json.RawMessage `json:"rules"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&wrap); err != nil {
			return fmt.Errorf("policy: %s: %w", name, err)
		}
		raw = wrap.Rules
		if len(raw) == 0 {
			return nil
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("policy: %s: %w", name, err)
	}
	return nil
}

// Load reads every .json, .yaml and .yml file directly in defaultsDir as
// the defaults and every one in overlayDir as an overlay layer, each in
// file-name order, and composes them. A missing directory is empty (and an
// empty rule set denies everything).
func Load(fsys fs.FS, defaultsDir, overlayDir string) (*RuleSet, error) {
	var defaults []Rule
	err := eachFile(fsys, defaultsDir, func(name string, data []byte) error {
		rules, err := ParseRules(name, data)
		defaults = append(defaults, rules...)
		return err
	})
	if err != nil {
		return nil, err
	}
	var layers [][]OverlayRule
	err = eachFile(fsys, overlayDir, func(name string, data []byte) error {
		layer, err := ParseOverlay(name, data)
		if len(layer) > 0 {
			layers = append(layers, layer)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return Compose(defaults, layers...)
}

func eachFile(fsys fs.FS, dir string, fn func(name string, data []byte) error) error {
	if dir == "" {
		return nil
	}
	entries, err := fs.ReadDir(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		n := e.Name()
		ext := strings.ToLower(path.Ext(n))
		if e.IsDir() || strings.HasPrefix(n, ".") || (ext != ".json" && ext != ".yaml" && ext != ".yml") {
			continue
		}
		p := path.Join(dir, n)
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return fmt.Errorf("policy: %w", err)
		}
		if err := fn(p, data); err != nil {
			return err
		}
	}
	return nil
}
