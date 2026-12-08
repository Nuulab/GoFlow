package browserbase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nuulab/goflow/pkg/tools"
)

// AsTool returns the tool as a *tools.Tool named "browserbase". Each call
// opens a new browser session and closes it afterwards, so state does not
// carry over between calls; use SessionToolkit for multi-step browsing.
// Input: {"action": "navigate|click|type|screenshot|extract", "url", "selector", "text"}.
func (t *Tool) AsTool() *tools.Tool {
	return &tools.Tool{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: tools.Schema{
			Type: "object",
			Properties: map[string]tools.Property{
				"action":   {Type: "string", Description: "Browser action", Enum: []string{"navigate", "click", "type", "screenshot", "extract"}},
				"url":      {Type: "string", Description: "URL for navigate"},
				"selector": {Type: "string", Description: "CSS selector for click, type and extract"},
				"text":     {Type: "string", Description: "Text for type"},
			},
			Required: []string{"action"},
		},
		Execute: t.Execute,
	}
}

// NewGoFlowTool returns a ready-to-register *tools.Tool ("browserbase").
func NewGoFlowTool(apiKey, projectID string) *tools.Tool {
	return NewTool(apiKey, projectID).AsTool()
}

// Toolkit returns a toolkit with the one-shot "browserbase" tool.
func Toolkit(apiKey, projectID string) *tools.Toolkit {
	return &tools.Toolkit{
		Name:        "browserbase",
		Description: "Browser automation with Browserbase",
		Tools:       []*tools.Tool{NewGoFlowTool(apiKey, projectID)},
	}
}

// SessionToolkit returns tools bound to one open browser session, so page
// state persists between calls: browser_navigate, browser_click,
// browser_type, browser_extract_text, browser_extract_html and
// browser_screenshot. The caller owns the session and must Close it.
func SessionToolkit(s *Session) *tools.Toolkit {
	str := func(desc string) tools.Property { return tools.Property{Type: "string", Description: desc} }
	actionResult := func(name string, res *ActionResult, err error) (string, error) {
		if err != nil {
			return "", err
		}
		if res != nil && res.Error != "" {
			return fmt.Sprintf("Error: %s", res.Error), nil
		}
		return fmt.Sprintf("%s completed", name), nil
	}
	return &tools.Toolkit{
		Name:        "browserbase_session",
		Description: "Control a persistent Browserbase browser session",
		Tools: []*tools.Tool{
			{
				Name:        "browser_navigate",
				Description: "Open a URL in the browser",
				Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{"url": str("URL to open")}, Required: []string{"url"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					u := stringArg(input, "url")
					res, err := s.Navigate(ctx, u)
					return actionResult("navigate to "+u, res, err)
				},
			},
			{
				Name:        "browser_click",
				Description: "Click the element matching a CSS selector",
				Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{"selector": str("CSS selector")}, Required: []string{"selector"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					sel := stringArg(input, "selector")
					res, err := s.Click(ctx, sel)
					return actionResult("click "+sel, res, err)
				},
			},
			{
				Name:        "browser_type",
				Description: "Type text into the element matching a CSS selector",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"selector": str("CSS selector"),
					"text":     str("Text to type"),
				}, Required: []string{"selector", "text"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					var in struct {
						Selector string `json:"selector"`
						Text     string `json:"text"`
					}
					if err := json.Unmarshal([]byte(input), &in); err != nil {
						return "", fmt.Errorf("invalid input: %w", err)
					}
					res, err := s.Type(ctx, in.Selector, in.Text)
					return actionResult("type into "+in.Selector, res, err)
				},
			},
			{
				Name:        "browser_extract_text",
				Description: "Return the text content of the element matching a CSS selector (default body)",
				Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{"selector": str("CSS selector (default body)")}},
				Execute: func(ctx context.Context, input string) (string, error) {
					return s.ExtractText(ctx, defaultSelector(stringArg(input, "selector")))
				},
			},
			{
				Name:        "browser_extract_html",
				Description: "Return the HTML of the element matching a CSS selector (default body)",
				Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{"selector": str("CSS selector (default body)")}},
				Execute: func(ctx context.Context, input string) (string, error) {
					return s.ExtractHTML(ctx, defaultSelector(stringArg(input, "selector")))
				},
			},
			{
				Name:        "browser_screenshot",
				Description: "Take a screenshot; returns its size and base64 PNG data",
				Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{}},
				Execute: func(ctx context.Context, input string) (string, error) {
					img, err := s.Screenshot(ctx)
					if err != nil {
						return "", err
					}
					b, _ := json.Marshal(map[string]any{"bytes": len(img), "base64": base64.StdEncoding.EncodeToString(img)})
					return string(b), nil
				},
			},
		},
	}
}

// stringArg reads key from a JSON object input, or uses a plain string input.
func stringArg(input, key string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(input), &m); err == nil {
		if v, ok := m[key].(string); ok {
			return v
		}
		return ""
	}
	return strings.TrimSpace(input)
}

func defaultSelector(sel string) string {
	if sel == "" {
		return "body"
	}
	return sel
}
