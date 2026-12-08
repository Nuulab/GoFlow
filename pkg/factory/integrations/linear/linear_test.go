package linear

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/integrations/tracker"
)

type fakeIssue struct {
	ID, Identifier, Title, Description, StateID string
	Priority                                    int
	LabelIDs                                    []string
	Attachments                                 map[string]map[string]any // url -> input
	Comments                                    []string
}

// fakeLinear answers the GraphQL documents the adapter sends.
type fakeLinear struct {
	t       *testing.T
	mu      sync.Mutex
	issues  map[string]*fakeIssue
	labels  map[string]string // name -> id
	creates int
	updates []map[string]any
	seq     int
}

var states = []map[string]any{
	{"id": "st-backlog", "name": "Backlog", "type": "backlog", "position": 0},
	{"id": "st-todo", "name": "Todo", "type": "unstarted", "position": 1},
	{"id": "st-prog", "name": "In Progress", "type": "started", "position": 2},
	{"id": "st-review", "name": "In Review", "type": "started", "position": 3},
	{"id": "st-done", "name": "Done", "type": "completed", "position": 4},
	{"id": "st-cancel", "name": "Canceled", "type": "canceled", "position": 5},
}

func stateByID(id string) map[string]any {
	for _, s := range states {
		if s["id"] == id {
			return s
		}
	}
	return map[string]any{}
}

func (f *fakeLinear) issueJSON(is *fakeIssue) map[string]any {
	var labels, atts []any
	for name, id := range f.labels {
		for _, l := range is.LabelIDs {
			if l == id {
				labels = append(labels, map[string]any{"id": id, "name": name})
			}
		}
	}
	for u := range is.Attachments {
		atts = append(atts, map[string]any{"url": u})
	}
	st := stateByID(is.StateID)
	return map[string]any{"id": is.ID, "identifier": is.Identifier, "url": "https://linear.app/acme/issue/" + is.Identifier,
		"title": is.Title, "description": is.Description, "updatedAt": "2026-12-07T10:00:00Z",
		"state":  map[string]any{"id": st["id"], "name": st["name"], "type": st["type"]},
		"labels": map[string]any{"nodes": labels}, "attachments": map[string]any{"nodes": atts}}
}

func (f *fakeLinear) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer lin-oauth" {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "auth", "extensions": map[string]any{"code": "AUTHENTICATION_ERROR"}}}})
		return
	}
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	q, v := req.Query, req.Variables
	data := map[string]any{}
	in, _ := v["input"].(map[string]any)
	switch {
	case strings.Contains(q, "workflowStates"):
		if v["team"] != "team-1" {
			f.t.Errorf("team %v", v["team"])
		}
		data["workflowStates"] = map[string]any{"nodes": states}
	case strings.Contains(q, "issueLabelCreate"):
		f.seq++
		id := fmt.Sprintf("lbl-%d", f.seq)
		f.labels[in["name"].(string)] = id
		data["issueLabelCreate"] = map[string]any{"success": true, "issueLabel": map[string]any{"id": id}}
	case strings.Contains(q, "issueLabels"):
		var nodes []any
		for _, n := range v["names"].([]any) {
			if id, ok := f.labels[n.(string)]; ok {
				nodes = append(nodes, map[string]any{"id": id, "name": n})
			}
		}
		data["issueLabels"] = map[string]any{"nodes": nodes}
	case strings.Contains(q, "issueCreate"):
		f.seq++
		f.creates++
		is := &fakeIssue{ID: fmt.Sprintf("uuid-%d", f.seq), Identifier: fmt.Sprintf("ENG-%d", f.seq), Title: in["title"].(string),
			Description: in["description"].(string), StateID: "st-backlog", Attachments: map[string]map[string]any{}}
		for _, l := range in["labelIds"].([]any) {
			is.LabelIDs = append(is.LabelIDs, l.(string))
		}
		if p, ok := in["priority"].(float64); ok {
			is.Priority = int(p)
		}
		f.issues[is.ID] = is
		data["issueCreate"] = map[string]any{"success": true, "issue": map[string]any{"id": is.ID, "identifier": is.Identifier, "url": "https://linear.app/x"}}
	case strings.Contains(q, "attachmentCreate"):
		is := f.issues[in["issueId"].(string)]
		is.Attachments[in["url"].(string)] = in // same URL: same attachment
		data["attachmentCreate"] = map[string]any{"success": true}
	case strings.Contains(q, "attachmentsForURL"):
		var nodes []any
		for _, is := range f.issues {
			if _, ok := is.Attachments[v["url"].(string)]; ok {
				nodes = append(nodes, map[string]any{"issue": f.issueJSON(is)})
			}
		}
		data["attachmentsForURL"] = map[string]any{"nodes": nodes}
	case strings.Contains(q, "issueUpdate"):
		is := f.issues[v["id"].(string)]
		f.updates = append(f.updates, in)
		if s, ok := in["stateId"].(string); ok {
			is.StateID = s
		}
		if t, ok := in["title"].(string); ok {
			is.Title = t
		}
		if ls, ok := in["labelIds"].([]any); ok {
			is.LabelIDs = nil
			for _, l := range ls {
				is.LabelIDs = append(is.LabelIDs, l.(string))
			}
		}
		data["issueUpdate"] = map[string]any{"success": true}
	case strings.Contains(q, "commentCreate"):
		is := f.issues[in["issueId"].(string)]
		is.Comments = append(is.Comments, in["body"].(string))
		data["commentCreate"] = map[string]any{"success": true}
	case strings.Contains(q, "comments(last"):
		var nodes []any
		for _, c := range f.issues[v["id"].(string)].Comments {
			nodes = append(nodes, map[string]any{"body": c})
		}
		data["issue"] = map[string]any{"comments": map[string]any{"nodes": nodes}}
	case strings.Contains(q, "issue(id"):
		is, ok := f.issues[v["id"].(string)]
		if !ok {
			json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "Entity not found: Issue"}}})
			return
		}
		data["issue"] = f.issueJSON(is)
	default:
		f.t.Errorf("unexpected query %s", q)
	}
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func newTestClient(t *testing.T) (*Client, *fakeLinear) {
	f := &fakeLinear{t: t, issues: map[string]*fakeIssue{}, labels: map[string]string{"factory": "lbl-factory"}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(Config{Endpoint: srv.URL, TeamID: "team-1", AnchorBaseURL: "https://mc.example/",
		Token:         func(context.Context) (string, error) { return "lin-oauth", nil },
		WebhookSecret: []byte("linear-secret"), AppActorID: "app-user"})
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestLinearSync(t *testing.T) {
	c, f := newTestClient(t)
	ctx := context.Background()
	if h, err := c.Health(ctx); err != nil || !h.OK {
		t.Fatalf("health %+v %v", h, err)
	}
	wo := tracker.WorkOrder{ID: "wo1", Key: "GF-7", Title: "Export", Description: "Do it <img src=x onerror=alert(1)>\nnow",
		AcceptanceCriteria: []string{"CSV"}, Priority: "high", Status: "ready", MissionKey: "GF-M3", URL: "https://mc.example/work-orders/GF-7"}
	res, err := tracker.Sync(ctx, c, wo, tracker.IssueRef{}, "ev1:tracker")
	if err != nil || !res.Created || res.Ref.Key != "ENG-1" {
		t.Fatalf("%+v %v", res, err)
	}
	is := f.issues[res.Ref.ID]
	if is.Priority != 2 || strings.Contains(is.Description, "<img") || !strings.Contains(is.Description, "> Do it") {
		t.Fatalf("issue %+v", is)
	}
	att := is.Attachments["https://mc.example/work-orders/GF-7"]
	if att == nil || att["title"] != "GF-7" || att["metadata"].(map[string]any)["status"] != "ready" {
		t.Fatalf("attachment %v", att)
	}
	if res.Status != tracker.StatusMoved || is.StateID != "st-todo" {
		t.Fatalf("ready -> %s %s", res.Status, is.StateID)
	}

	// A retry with no stored id finds the issue by the anchor URL.
	wo.Status = "in_review"
	res, err = tracker.Sync(ctx, c, wo, tracker.IssueRef{}, "ev2:tracker")
	if err != nil || res.Created || f.creates != 1 {
		t.Fatalf("duplicate: %+v %v", res, err)
	}
	if res.Status != tracker.StatusMoved || is.StateID != "st-review" {
		t.Fatalf("in_review -> %s %s", res.Status, is.StateID)
	}
	if out, _ := c.SetStatus(ctx, res.Ref, "in_review", "ev3:tracker"); out != tracker.StatusAlready {
		t.Fatalf("again %s", out)
	}
	// Blocked: field only, plus the goflow:blocked label; leaving blocked removes it.
	if out, err := c.SetStatus(ctx, res.Ref, "blocked", "ev4:tracker"); err != nil || out != tracker.StatusFieldOnly {
		t.Fatalf("blocked %s %v", out, err)
	}
	if len(is.LabelIDs) != 2 || is.Attachments["https://mc.example/work-orders/GF-7"]["metadata"].(map[string]any)["status"] != "blocked" {
		t.Fatalf("blocked labels %v", is.LabelIDs)
	}
	if out, _ := c.SetStatus(ctx, res.Ref, "done", "ev5:tracker"); out != tracker.StatusMoved || is.StateID != "st-done" || len(is.LabelIDs) != 1 {
		t.Fatalf("done %s %s %v", out, is.StateID, is.LabelIDs)
	}

	// Comments once per key.
	for i := 0; i < 2; i++ {
		if err := c.PostComment(ctx, res.Ref, "Merged <b>now</b>", "ev6:tracker"); err != nil {
			t.Fatal(err)
		}
	}
	if len(is.Comments) != 1 || !strings.HasSuffix(is.Comments[0], "<!-- goflow:ev6:tracker -->") || strings.Contains(is.Comments[0], "<b>") {
		t.Fatalf("comments %q", is.Comments)
	}

	got, err := c.GetIssue(ctx, res.Ref)
	if err != nil || got.WorkOrderKey != "GF-7" || got.Status != "Done" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := c.GetIssue(ctx, tracker.IssueRef{ID: "nope"}); tracker.Classify(err) != tracker.ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
	bad, _ := New(Config{Endpoint: c.cfg.Endpoint, TeamID: "team-1", AnchorBaseURL: "https://mc.example",
		Token: func(context.Context) (string, error) { return "wrong", nil }})
	if _, err := bad.States(ctx); tracker.Classify(err) != tracker.ErrAuth {
		t.Fatalf("auth class: %v", err)
	}
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func TestLinearWebhook(t *testing.T) {
	c, _ := newTestClient(t)
	now := time.UnixMilli(1_800_000_000_000)
	c.cfg.Now = func() time.Time { return now }
	body := []byte(`{"action":"update","type":"Issue","actor":{"id":"person-1"},"webhookTimestamp":1800000000000,
	  "data":{"id":"uuid-1","identifier":"ENG-1","title":"New","state":{"name":"Done","type":"completed"}},
	  "updatedFrom":{"stateId":"st-prog","title":"Old"}}`)
	h := http.Header{}
	h.Set("Linear-Signature", sign("linear-secret", body))
	h.Set("Linear-Delivery", "del-1")
	d, err := c.VerifyWebhook(h, body)
	if err != nil || d.ID != "del-1" {
		t.Fatalf("%v %+v", err, d)
	}
	ch, err := c.ParseWebhook(d)
	if err != nil || len(ch) != 2 || ch[0].Kind != tracker.ChangeStatusMovedByPerson || ch[0].Status != "Done" || ch[1].Kind != tracker.ChangeTitleEdited {
		t.Fatalf("%v %+v", err, ch)
	}

	h.Set("Linear-Signature", sign("wrong", body))
	if _, err := c.VerifyWebhook(h, body); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("wrong secret: %v", err)
	}
	now = now.Add(2 * time.Minute)
	h.Set("Linear-Signature", sign("linear-secret", body))
	if _, err := c.VerifyWebhook(h, body); !errors.Is(err, ErrStale) {
		t.Fatalf("replay: %v", err)
	}

	echo := []byte(`{"action":"update","type":"Issue","actor":{"id":"app-user"},"data":{"id":"x"},"updatedFrom":{"stateId":"a"}}`)
	if ch, _ := c.ParseWebhook(&tracker.Delivery{Body: echo}); ch[0].Kind != tracker.ChangeIgnored {
		t.Fatalf("echo %+v", ch)
	}
	own := []byte(`{"action":"create","type":"Comment","actor":{"id":"p"},"data":{"id":"c1","issueId":"uuid-1","body":"x\n\n<!-- goflow:ev:tracker -->"}}`)
	if ch, _ := c.ParseWebhook(&tracker.Delivery{Body: own}); ch[0].Kind != tracker.ChangeIgnored {
		t.Fatalf("own comment %+v", ch)
	}
	person := []byte(`{"action":"create","type":"Comment","actor":{"id":"p"},"data":{"id":"c2","issueId":"uuid-1","body":"Please hurry"}}`)
	if ch, _ := c.ParseWebhook(&tracker.Delivery{Body: person}); ch[0].Kind != tracker.ChangeCommented || ch[0].IssueID != "uuid-1" || ch[0].Text != "Please hurry" {
		t.Fatalf("comment %+v", ch)
	}
}
