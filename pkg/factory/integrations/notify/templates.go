package notify

import (
	"fmt"
	"strings"
	"text/template"
	"time"
)

// Event is a "needs you" item: what a person must act on. It has no
// description, diff or code on purpose: a notification names the item and
// links to it.
type Event struct {
	ID       string    `json:"id"` // becomes Message.EventID
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Key      string    `json:"key"`
	URL      string    `json:"url"`
	Project  string    `json:"project,omitempty"`
	Reason   string    `json:"reason,omitempty"` // a code, e.g. qa_retries_exhausted
	Severity Severity  `json:"severity,omitempty"`
	Due      time.Time `json:"due,omitzero"`
	Count    int       `json:"count,omitempty"` // e.g. failed attempts
	To       []string  `json:"to,omitempty"`
}

// Template renders one kind: Subject and Body are text/template strings
// over Event.
type Template struct {
	Subject string
	Body    string
}

// Event kinds with built-in templates.
const (
	KindApprovalWaiting     = "approval_waiting"
	KindApprovalReminder    = "approval_reminder"
	KindApprovalLapsed      = "approval_lapsed"
	KindWorkOrderBlocked    = "work_order_blocked"
	KindEscalation          = "escalation"
	KindQARetriesExhausted  = "qa_retries_exhausted"
	KindPreviewFailed       = "preview_failed"
	KindDeliveryParked      = "delivery_parked"
	KindAccessTokenExpiring = "access_token_expiring"
	KindIssueAssigned       = "issue_assigned"
	KindSampleAuditDue      = "sample_audit_due"
	KindAlert               = "alert"
)

// Templates are the built-in "needs you" templates. Copy and change the map
// to override one; RenderWith takes your own.
var Templates = map[string]Template{
	KindApprovalWaiting: {
		Subject: "Needs you: approve {{.Key}} {{.Title}}",
		Body:    "{{.Key}} {{.Title}} is waiting for your approval{{with .Project}} in {{.}}{{end}}.{{if not .Due.IsZero}}\nDue {{.Due.Format \"Mon 2 Jan 15:04 MST\"}}.{{end}}",
	},
	KindApprovalReminder: {
		Subject: "Reminder: {{.Key}} still needs your approval",
		Body:    "{{.Key}} {{.Title}} is still waiting for your approval.{{if not .Due.IsZero}}\nIt lapses {{.Due.Format \"Mon 2 Jan 15:04 MST\"}}.{{end}}",
	},
	KindApprovalLapsed: {
		Subject: "Lapsed: approval of {{.Key}}",
		Body:    "The approval of {{.Key}} {{.Title}} lapsed without a decision.",
	},
	KindWorkOrderBlocked: {
		Subject: "Blocked: {{.Key}} {{.Title}}",
		Body:    "{{.Key}} {{.Title}} is blocked{{with .Reason}} ({{.}}){{end}} and needs a person.",
	},
	KindEscalation: {
		Subject: "Escalation: {{.Key}}{{with .Reason}} {{.}}{{end}}",
		Body:    "{{.Key}} {{.Title}} was escalated{{with .Reason}}: {{.}}{{end}}.",
	},
	KindQARetriesExhausted: {
		Subject: "QA retries exhausted: {{.Key}}",
		Body:    "{{.Key}} {{.Title}} failed its QA receipt {{if .Count}}{{.Count}} times{{else}}too often{{end}} and stopped for a person.",
	},
	KindPreviewFailed: {
		Subject: "Preview did not start: {{.Key}}",
		Body:    "The preview of {{.Key}} {{.Title}} could not start{{with .Reason}} ({{.}}){{end}}.",
	},
	KindDeliveryParked: {
		Subject: "Integration delivery parked: {{.Key}}",
		Body:    "A delivery for {{.Key}} {{.Title}} was parked after its retries{{with .Reason}} ({{.}}){{end}}. Replay it from Integrations.",
	},
	KindAccessTokenExpiring: {
		Subject: "Your access token {{.Key}} expires soon",
		Body:    "Your personal access token {{.Key}}{{with .Title}} ({{.}}){{end}} expires{{if not .Due.IsZero}} {{.Due.Format \"Mon 2 Jan\"}}{{else}} in 7 days{{end}}. Create a new one if you still need it.",
	},
	KindIssueAssigned: {
		Subject: "Assigned to you: {{.Key}} {{.Title}}",
		Body:    "{{.Key}} {{.Title}} was assigned to you.",
	},
	KindSampleAuditDue: {
		Subject: "Sample audit due: {{.Key}}",
		Body:    "A sample audit of {{.Key}} {{.Title}} is due.",
	},
	KindAlert: {
		Subject: "[{{.Severity}}] {{.Title}}",
		Body:    "{{.Title}}{{with .Reason}}: {{.}}{{end}}.",
	},
}

// Render renders e with the built-in Templates.
func Render(e Event) (Message, error) { return RenderWith(Templates, e) }

// RenderWith renders e with tpls[e.Kind]. Title, Key and Reason are cut to
// one line, so a crafted title cannot add lines to an email.
func RenderWith(tpls map[string]Template, e Event) (Message, error) {
	t, ok := tpls[e.Kind]
	if !ok {
		return Message{}, fmt.Errorf("notify: no template for kind %q", e.Kind)
	}
	e.Title, e.Key, e.Reason, e.Project = cut(oneLine(e.Title), 200), oneLine(e.Key), oneLine(e.Reason), oneLine(e.Project)
	if e.Severity == "" {
		e.Severity = SeverityNormal
	}
	subject, err := exec("subject", t.Subject, e)
	if err != nil {
		return Message{}, err
	}
	body, err := exec("body", t.Body, e)
	if err != nil {
		return Message{}, err
	}
	if e.URL != "" {
		body += "\n\nOpen: " + e.URL
	}
	return Message{EventID: e.ID, Kind: e.Kind, Severity: e.Severity, Subject: oneLine(subject), Text: body,
		Title: e.Title, Key: e.Key, URL: e.URL, To: e.To}, nil
}

func exec(name, src string, e Event) (string, error) {
	tpl, err := template.New(name).Option("missingkey=error").Parse(src)
	if err != nil {
		return "", fmt.Errorf("notify: template %s: %w", name, err)
	}
	var b strings.Builder
	if err := tpl.Execute(&b, e); err != nil {
		return "", fmt.Errorf("notify: template %s: %w", name, err)
	}
	return b.String(), nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
