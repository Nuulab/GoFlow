// Package tracker is the shared work-tracker model of GoFlow Factory: one
// Tracker interface that Jira (package jira) and Linear (package linear)
// implement, the mapping from work order statuses and fields to a tracker's
// own, and Sync, which mirrors one work order onto its remote issue without
// ever creating a duplicate.
//
// The rules: the work order is the source of truth and the tracker mirrors
// it; the status mapping runs one way (a status a person moves in the tracker is
// reported as StatusMovedByPerson and never applied); every write is
// idempotent on a delivery key; and creates look the issue up by its anchor
// first.
//
// The package does not depend on the factory root: WorkOrder is its own
// projection, which pkg/factory's WorkOrder maps onto field by field.
package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Kind names a tracker.
type Kind string

const (
	KindJira   Kind = "jira"
	KindLinear Kind = "linear"
	KindFake   Kind = "fake"
)

// WorkOrder is the outbound projection of a work order.
type WorkOrder struct {
	ID                 string   `json:"id"`
	Key                string   `json:"key"` // GF-12; the anchor
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	AcceptanceCriteria []string `json:"acceptance_criteria,omitempty"`
	Kind               string   `json:"kind,omitempty"`     // story, bug, chore, spike, research
	Priority           string   `json:"priority,omitempty"` // critical, high, normal, low
	Status             string   `json:"status"`             // the work order status
	MissionKey         string   `json:"mission_key,omitempty"`
	Origin             string   `json:"origin,omitempty"`
	SourceRefs         []string `json:"source_refs,omitempty"`
	EstimateHours      float64  `json:"estimate_hours,omitempty"`
	URL                string   `json:"url,omitempty"` // the work order in the console
}

// IssueRef identifies a remote issue. ID is stable (Jira's numeric id, not
// its key, which changes on a move; Linear's UUID).
type IssueRef struct {
	ID  string `json:"id"`
	Key string `json:"key,omitempty"` // ABC-12 (Jira), ENG-12 (Linear)
	URL string `json:"url,omitempty"`
}

// Issue is a remote issue as read back.
type Issue struct {
	IssueRef
	Title        string    `json:"title"`
	Description  string    `json:"description"` // plain text (Jira ADF is flattened)
	Status       string    `json:"status"`      // the remote status or state name
	StatusType   string    `json:"status_type"` // Jira status category key, Linear state type
	Labels       []string  `json:"labels,omitempty"`
	WorkOrderKey string    `json:"work_order_key,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Anchor finds an issue: by remote id when known, else by the work order key
// (Jira label, Linear attachment URL).
type Anchor struct {
	IssueID      string
	WorkOrderKey string
}

// DeliveryKey makes a write idempotent ("<event id>:tracker").
type DeliveryKey string

// Marker is the text a comment ends with so a retry finds it.
func (k DeliveryKey) Marker() string { return "goflow:" + string(k) }

// StatusOutcome is what SetStatus did.
type StatusOutcome string

const (
	StatusMoved     StatusOutcome = "moved"      // the remote workflow moved
	StatusAlready   StatusOutcome = "already"    // it was already there; nothing sent
	StatusFieldOnly StatusOutcome = "field_only" // only the factory status field/attachment changed
	StatusUnmapped  StatusOutcome = "unmapped"   // no reachable target; the field was still written
)

// Health is a link's health.
type Health struct {
	OK      bool     `json:"ok"`
	Detail  string   `json:"detail,omitempty"`
	Missing []string `json:"missing,omitempty"` // fields or states the mapping needs
}

// Delivery is a verified webhook.
type Delivery struct {
	ID     string // the provider's delivery id: the dedup key
	Header http.Header
	Body   []byte
}

// ChangeKind is the closed set of inbound changes.
type ChangeKind string

const (
	ChangeCreated             ChangeKind = "created"
	ChangeTitleEdited         ChangeKind = "title_edited"
	ChangeDescriptionEdited   ChangeKind = "description_edited"
	ChangeCommented           ChangeKind = "commented"
	ChangeStatusMovedByPerson ChangeKind = "status_moved_by_person"
	ChangeFieldEditedByPerson ChangeKind = "field_edited_by_person"
	ChangeDeleted             ChangeKind = "deleted"
	ChangeIgnored             ChangeKind = "ignored"
)

// Change is one inbound change. It is a hint: re-read the issue before
// acting, and never apply a status (the mapping runs one way).
type Change struct {
	Kind      ChangeKind `json:"kind"`
	IssueID   string     `json:"issue_id"`
	IssueKey  string     `json:"issue_key,omitempty"`
	Actor     string     `json:"actor,omitempty"`
	Title     string     `json:"title,omitempty"`
	Text      string     `json:"text,omitempty"` // description or comment body, plain text
	CommentID string     `json:"comment_id,omitempty"`
	Status    string     `json:"status,omitempty"` // the status the person chose
	Field     string     `json:"field,omitempty"`
	Reason    string     `json:"reason,omitempty"` // why ignored
	At        time.Time  `json:"at"`
}

// Tracker is one work tracker linked to one project. Every write is
// idempotent on its DeliveryKey.
type Tracker interface {
	Kind() Kind
	// Health checks credentials, reachability and that the mapping is complete.
	Health(ctx context.Context) (Health, error)
	// FindIssue looks an issue up by anchor; nil, nil when there is none.
	FindIssue(ctx context.Context, a Anchor) (*Issue, error)
	GetIssue(ctx context.Context, ref IssueRef) (*Issue, error)
	CreateIssue(ctx context.Context, wo WorkOrder, key DeliveryKey) (IssueRef, error)
	UpdateIssue(ctx context.Context, ref IssueRef, wo WorkOrder, key DeliveryKey) error
	// SetStatus moves the remote status as close to status as the mapping
	// allows; the factory status field is written either way.
	SetStatus(ctx context.Context, ref IssueRef, status string, key DeliveryKey) (StatusOutcome, error)
	// PostComment posts body once per key (a retry finds the marker).
	PostComment(ctx context.Context, ref IssueRef, body string, key DeliveryKey) error
	// VerifyWebhook checks a webhook on the raw body before it is parsed. Pure.
	VerifyWebhook(h http.Header, body []byte) (*Delivery, error)
	ParseWebhook(d *Delivery) ([]Change, error)
}

/* ───────────────────────── errors ───────────────────────── */

// ErrorClass sorts tracker errors.
type ErrorClass string

const (
	ErrRetryable ErrorClass = "retryable" // 408, 425, 429, 5xx, network
	ErrAuth      ErrorClass = "auth"      // 401 or 403: an escalation
	ErrNotFound  ErrorClass = "not_found" // the issue was deleted remotely
	ErrMapping   ErrorClass = "mapping"   // a status or field has no mapping
	ErrPermanent ErrorClass = "permanent" // any other 4xx
)

// Error is a classified tracker error.
type Error struct {
	Class      ErrorClass
	Status     int
	RetryAfter time.Duration
	Detail     string
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("tracker %s (%d): %s", e.Class, e.Status, e.Detail)
	}
	return fmt.Sprintf("tracker %s: %s", e.Class, e.Detail)
}

// Classify returns the class of err (ErrPermanent for unclassified errors,
// ErrRetryable for network timeouts).
func Classify(err error) ErrorClass {
	var te *Error
	if errors.As(err, &te) {
		return te.Class
	}
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) && ne.Timeout() {
		return ErrRetryable
	}
	return ErrPermanent
}

// HTTPError classifies a non-2xx HTTP answer.
func HTTPError(status int, retryAfter time.Duration, detail string) *Error {
	e := &Error{Status: status, RetryAfter: retryAfter, Detail: detail}
	switch {
	case status == 408 || status == 425 || status == 429 || status >= 500:
		e.Class = ErrRetryable
	case status == 401 || status == 403:
		e.Class = ErrAuth
	case status == 404:
		e.Class = ErrNotFound
	default:
		e.Class = ErrPermanent
	}
	return e
}

/* ───────────────────────── mapping ───────────────────────── */

// Target is where one work order status goes in the tracker.
type Target struct {
	// Types are status categories (Jira: "new", "indeterminate", "done") or
	// state types (Linear: "triage", "backlog", "unstarted", "started",
	// "completed", "canceled"), tried in order.
	Types []string `json:"types,omitempty"`
	// Names are preferred status names, tried before Types ("In Review").
	Names []string `json:"names,omitempty"`
	// FieldOnly leaves the remote workflow alone; only the factory field moves.
	FieldOnly bool `json:"field_only,omitempty"`
	// Resolution is Jira's resolution for a done target ("Done", "Won't Do").
	Resolution string `json:"resolution,omitempty"`
	// Label is added while in this status (Linear "goflow:blocked").
	Label string `json:"label,omitempty"`
}

// Mapping is a link's field_map: statuses, priorities, issue types and the
// remote names of the factory fields.
type Mapping struct {
	Status    map[string]Target `json:"status"`
	Priority  map[string]string `json:"priority,omitempty"`
	IssueType map[string]string `json:"issue_type,omitempty"`
	// Fields names the remote fields of the factory data (Jira custom field
	// names or ids): "key", "status", "mission", "origin", "source_refs",
	// "estimate_hours".
	Fields map[string]string `json:"fields,omitempty"`
	// AnchorLabelPrefix makes the anchor label (default "goflow-": the label
	// of GF-12 is "goflow-GF-12"). FactoryLabel is added to every issue
	// (default "factory").
	AnchorLabelPrefix string `json:"anchor_label_prefix,omitempty"`
	FactoryLabel      string `json:"factory_label,omitempty"`
}

// TargetFor returns the target of a work order status.
func (m Mapping) TargetFor(status string) (Target, bool) {
	t, ok := m.Status[status]
	return t, ok
}

// AnchorLabel is the exact-match search label of a work order key.
func (m Mapping) AnchorLabel(woKey string) string {
	p := m.AnchorLabelPrefix
	if p == "" {
		p = "goflow-"
	}
	return p + woKey
}

// Label returns FactoryLabel or "factory".
func (m Mapping) Label() string {
	if m.FactoryLabel == "" {
		return "factory"
	}
	return m.FactoryLabel
}

// DefaultJiraMapping is the default Jira mapping, by status category then
// name, plus the factory's field names.
func DefaultJiraMapping() Mapping {
	return Mapping{
		Status: map[string]Target{
			"new":        {Types: []string{"new"}, Names: []string{"To Do"}},
			"approved":   {FieldOnly: true},
			"ready":      {FieldOnly: true},
			"planning":   {FieldOnly: true},
			"in_mission": {Types: []string{"indeterminate"}, Names: []string{"In Progress"}},
			"in_review":  {Types: []string{"indeterminate"}, Names: []string{"In Review", "In Progress"}},
			"uat":        {Types: []string{"done"}, Names: []string{"UAT", "In QA"}},
			"done":       {Types: []string{"done"}, Names: []string{"Done"}, Resolution: "Done"},
			"blocked":    {FieldOnly: true},
			"cancelled":  {Types: []string{"done"}, Names: []string{"Won't Do"}, Resolution: "Won't Do"},
		},
		Priority:  map[string]string{"critical": "Highest", "high": "High", "normal": "Medium", "low": "Low"},
		IssueType: map[string]string{"story": "Task", "bug": "Bug", "chore": "Task", "spike": "Task", "research": "Task", "": "Task"},
		Fields: map[string]string{
			"key": "Factory work order key", "status": "Factory status", "mission": "Factory mission",
			"origin": "Factory origin", "source_refs": "Factory source refs", "estimate_hours": "Factory estimate (hours)",
		},
	}
}

// DefaultLinearMapping is the default Linear mapping, by state type then
// name. Linear priorities: 1 urgent, 2 high, 3 medium, 4 low.
func DefaultLinearMapping() Mapping {
	return Mapping{
		Status: map[string]Target{
			"new":        {Types: []string{"triage", "backlog"}},
			"approved":   {FieldOnly: true},
			"ready":      {Types: []string{"unstarted"}},
			"planning":   {FieldOnly: true},
			"in_mission": {Types: []string{"started"}, Names: []string{"In Progress"}},
			"in_review":  {Types: []string{"started"}, Names: []string{"In Review", "In Progress"}},
			"uat":        {Types: []string{"started", "completed"}, Names: []string{"UAT"}},
			"done":       {Types: []string{"completed"}},
			"blocked":    {FieldOnly: true, Label: "goflow:blocked"},
			"cancelled":  {Types: []string{"canceled"}},
		},
		Priority: map[string]string{"critical": "1", "high": "2", "normal": "3", "low": "4"},
	}
}

// RemoteState is one status a tracker workflow offers.
type RemoteState struct {
	ID   string
	Name string
	Type string
}

// Pick chooses the state for t among states: a name first (in t.Names
// order), then a type (in t.Types order). ok is false when nothing matches.
func (t Target) Pick(states []RemoteState) (RemoteState, bool) {
	for _, n := range t.Names {
		for _, s := range states {
			if strings.EqualFold(s.Name, n) {
				return s, true
			}
		}
	}
	for _, ty := range t.Types {
		for _, s := range states {
			if strings.EqualFold(s.Type, ty) {
				return s, true
			}
		}
	}
	return RemoteState{}, false
}

/* ───────────────────────── sync ───────────────────────── */

// SyncResult is what Sync did.
type SyncResult struct {
	Ref     IssueRef      `json:"ref"`
	Created bool          `json:"created"`
	Status  StatusOutcome `json:"status"`
}

// Sync mirrors wo onto its issue: when ref is empty it finds the issue by the
// work order key (a create retried after a timeout finds the first one) and
// creates it only when none exists; otherwise it updates it. Then it sets the
// status. Store the returned Ref on the work order.
func Sync(ctx context.Context, t Tracker, wo WorkOrder, ref IssueRef, key DeliveryKey) (SyncResult, error) {
	res := SyncResult{Ref: ref}
	if wo.Key == "" {
		return res, &Error{Class: ErrPermanent, Detail: "work order without key"}
	}
	if res.Ref.ID == "" {
		found, err := t.FindIssue(ctx, Anchor{WorkOrderKey: wo.Key})
		if err != nil {
			return res, err
		}
		if found != nil {
			res.Ref = found.IssueRef
		} else {
			created, err := t.CreateIssue(ctx, wo, key)
			if err != nil {
				return res, err
			}
			res.Ref, res.Created = created, true
		}
	}
	if !res.Created {
		if err := t.UpdateIssue(ctx, res.Ref, wo, key); err != nil {
			return res, err
		}
	}
	if wo.Status != "" {
		out, err := t.SetStatus(ctx, res.Ref, wo.Status, key)
		if err != nil {
			return res, err
		}
		res.Status = out
	}
	return res, nil
}
