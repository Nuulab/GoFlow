package tracker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Fake is an in-memory Tracker that records what would have been written.
// Use it in tests and while a live tracker is switched off.
type Fake struct {
	Mapping Mapping
	Secret  []byte // webhook HMAC secret (X-Goflow-Signature: hex)
	States  []RemoteState

	mu       sync.Mutex
	issues   map[string]*fakeIssue
	seq      int
	Comments map[string][]string // issue id -> bodies
	Writes   int                 // remote writes made
}

type fakeIssue struct {
	Issue
	field string // the factory status field
}

// NewFake returns a Fake with the Linear-style default mapping and states.
func NewFake() *Fake {
	return &Fake{
		Mapping:  DefaultLinearMapping(),
		States:   []RemoteState{{"s1", "Backlog", "backlog"}, {"s2", "Todo", "unstarted"}, {"s3", "In Progress", "started"}, {"s4", "Done", "completed"}, {"s5", "Canceled", "canceled"}},
		issues:   map[string]*fakeIssue{},
		Comments: map[string][]string{},
	}
}

func (f *Fake) Kind() Kind { return KindFake }

func (f *Fake) Health(context.Context) (Health, error) { return Health{OK: true}, nil }

func (f *Fake) FindIssue(_ context.Context, a Anchor) (*Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, is := range f.issues {
		if (a.IssueID != "" && is.ID == a.IssueID) || (a.IssueID == "" && is.WorkOrderKey == a.WorkOrderKey) {
			c := is.Issue
			return &c, nil
		}
	}
	return nil, nil
}

func (f *Fake) GetIssue(_ context.Context, ref IssueRef) (*Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	is, ok := f.issues[ref.ID]
	if !ok {
		return nil, &Error{Class: ErrNotFound, Status: 404, Detail: ref.ID}
	}
	c := is.Issue
	return &c, nil
}

func (f *Fake) CreateIssue(_ context.Context, wo WorkOrder, _ DeliveryKey) (IssueRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.Writes++
	ref := IssueRef{ID: fmt.Sprintf("fake-%d", f.seq), Key: fmt.Sprintf("FAKE-%d", f.seq)}
	f.issues[ref.ID] = &fakeIssue{Issue: Issue{IssueRef: ref, Title: wo.Title, Description: wo.Description,
		WorkOrderKey: wo.Key, Status: "Backlog", StatusType: "backlog", UpdatedAt: time.Now()}}
	return ref, nil
}

func (f *Fake) UpdateIssue(_ context.Context, ref IssueRef, wo WorkOrder, _ DeliveryKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	is, ok := f.issues[ref.ID]
	if !ok {
		return &Error{Class: ErrNotFound, Status: 404, Detail: ref.ID}
	}
	if is.Title != wo.Title || is.Description != wo.Description {
		is.Title, is.Description = wo.Title, wo.Description
		f.Writes++
	}
	return nil
}

func (f *Fake) SetStatus(_ context.Context, ref IssueRef, status string, _ DeliveryKey) (StatusOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	is, ok := f.issues[ref.ID]
	if !ok {
		return "", &Error{Class: ErrNotFound, Status: 404, Detail: ref.ID}
	}
	is.field = status
	t, ok := f.Mapping.TargetFor(status)
	if !ok {
		return "", &Error{Class: ErrMapping, Detail: "no mapping for status " + status}
	}
	if t.FieldOnly {
		return StatusFieldOnly, nil
	}
	st, ok := t.Pick(f.States)
	if !ok {
		return StatusUnmapped, nil
	}
	if is.Status == st.Name {
		return StatusAlready, nil
	}
	is.Status, is.StatusType = st.Name, st.Type
	f.Writes++
	return StatusMoved, nil
}

// FieldStatus returns the factory status field of an issue.
func (f *Fake) FieldStatus(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if is, ok := f.issues[id]; ok {
		return is.field
	}
	return ""
}

func (f *Fake) PostComment(_ context.Context, ref IssueRef, body string, key DeliveryKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.Comments[ref.ID] {
		if strings.HasSuffix(c, key.Marker()) {
			return nil
		}
	}
	f.Comments[ref.ID] = append(f.Comments[ref.ID], body+"\n"+key.Marker())
	f.Writes++
	return nil
}

// FakeChange is the body the Fake's webhook carries.
type FakeChange struct {
	DeliveryID string   `json:"delivery_id"`
	Changes    []Change `json:"changes"`
}

func (f *Fake) VerifyWebhook(h http.Header, body []byte) (*Delivery, error) {
	got, err := hex.DecodeString(h.Get("X-Goflow-Signature"))
	m := hmac.New(sha256.New, f.Secret)
	m.Write(body)
	if err != nil || len(f.Secret) == 0 || !hmac.Equal(got, m.Sum(nil)) {
		return nil, errors.New("fake webhook: bad signature")
	}
	var fc FakeChange
	if err := json.Unmarshal(body, &fc); err != nil {
		return nil, err
	}
	return &Delivery{ID: fc.DeliveryID, Header: h, Body: body}, nil
}

func (f *Fake) ParseWebhook(d *Delivery) ([]Change, error) {
	var fc FakeChange
	err := json.Unmarshal(d.Body, &fc)
	return fc.Changes, err
}
