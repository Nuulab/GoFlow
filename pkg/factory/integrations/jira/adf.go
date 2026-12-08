package jira

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/nuulab/goflow/pkg/factory/integrations/tracker"
)

// Node is an Atlassian Document Format node.
type Node struct {
	Type    string         `json:"type"`
	Version int            `json:"version,omitempty"`
	Text    string         `json:"text,omitempty"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Marks   []Mark         `json:"marks,omitempty"`
	Content []Node         `json:"content,omitempty"`
}

// Mark is an ADF text mark.
type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

func doc(content ...Node) Node { return Node{Type: "doc", Version: 1, Content: content} }

// paragraph puts text in text nodes (never parsed as markup), with hard
// breaks for newlines.
func paragraph(text string) Node {
	p := Node{Type: "paragraph"}
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			p.Content = append(p.Content, Node{Type: "hardBreak"})
		}
		if line != "" {
			p.Content = append(p.Content, Node{Type: "text", Text: line})
		}
	}
	return p
}

func heading(text string) Node {
	return Node{Type: "heading", Attrs: map[string]any{"level": 3}, Content: []Node{{Type: "text", Text: text}}}
}

func bulletList(items []string) Node {
	l := Node{Type: "bulletList"}
	for _, it := range items {
		l.Content = append(l.Content, Node{Type: "listItem", Content: []Node{paragraph(it)}})
	}
	return l
}

// DescriptionADF builds a work order's issue description: its text as
// paragraphs, the acceptance criteria as a list, the sources, and the
// console link as an inline card.
func DescriptionADF(wo tracker.WorkOrder) Node {
	var content []Node
	for _, para := range strings.Split(strings.TrimSpace(wo.Description), "\n\n") {
		if strings.TrimSpace(para) != "" {
			content = append(content, paragraph(para))
		}
	}
	if len(wo.AcceptanceCriteria) > 0 {
		content = append(content, heading("Acceptance criteria"), bulletList(wo.AcceptanceCriteria))
	}
	if len(wo.SourceRefs) > 0 {
		content = append(content, heading("Sources"), bulletList(wo.SourceRefs))
	}
	if wo.URL != "" {
		content = append(content, Node{Type: "paragraph", Content: []Node{
			{Type: "text", Text: "Work order " + wo.Key + ": "},
			{Type: "inlineCard", Attrs: map[string]any{"url": wo.URL}},
		}})
	}
	if len(content) == 0 {
		content = []Node{{Type: "paragraph"}}
	}
	return doc(content...)
}

// CommentADF is a comment body followed by the delivery marker in a muted
// colour.
func CommentADF(body, marker string) Node {
	var content []Node
	for _, para := range strings.Split(strings.TrimSpace(body), "\n\n") {
		content = append(content, paragraph(para))
	}
	content = append(content, Node{Type: "paragraph", Content: []Node{{
		Type: "text", Text: marker,
		Marks: []Mark{{Type: "textColor", Attrs: map[string]any{"color": "#97a0af"}}},
	}}})
	return doc(content...)
}

// FlattenADF returns the plain text of an ADF document (marks dropped,
// blocks separated by newlines). A JSON string (API v2 style) is returned
// as is.
func FlattenADF(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n Node
	if json.Unmarshal(raw, &n) != nil {
		return ""
	}
	var b strings.Builder
	flatten(&b, n)
	return strings.TrimSpace(b.String())
}

func flatten(b *strings.Builder, n Node) {
	switch n.Type {
	case "text":
		b.WriteString(n.Text)
		return
	case "hardBreak":
		b.WriteByte('\n')
		return
	case "inlineCard":
		if u, ok := n.Attrs["url"].(string); ok {
			b.WriteString(u)
		}
		return
	case "mention":
		if t, ok := n.Attrs["text"].(string); ok {
			b.WriteString(t)
		}
		return
	}
	for _, c := range n.Content {
		flatten(b, c)
	}
	switch n.Type {
	case "paragraph", "heading", "listItem", "codeBlock", "blockquote":
		b.WriteByte('\n')
	}
}

func hmacEqual(secret, msg, sig []byte) bool {
	m := hmac.New(sha256.New, secret)
	m.Write(msg)
	return hmac.Equal(sig, m.Sum(nil))
}

func verifyHMACHeader(secret, body []byte, header string) bool {
	hexSig, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	sig, err := hex.DecodeString(hexSig)
	return err == nil && hmacEqual(secret, body, sig)
}
