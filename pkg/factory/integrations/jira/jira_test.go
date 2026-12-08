package jira

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/integrations/tracker"
)

// fakeJira is a small Jira Cloud: fields, issues with labels and a workflow
// To Do -> In Progress -> Done, label search, transitions and comments.
type fakeJira struct {
	t           *testing.T
	mu          sync.Mutex
	issues      map[string]map[string]any // id -> fields
	statuses    map[string]string         // id -> status name
	comments    map[string][]json.RawMessage
	transitions int
	creates     int
	seq         int
}

var workflow = map[string]struct{ cat string }{
	"To Do": {"new"}, "In Progress": {"indeterminate"}, "Done": {"done"},
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer jira-token" {
		w.WriteHeader(401)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/rest/api/3")
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if v != nil {
			json.NewEncoder(w).Encode(v)
		}
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch {
	case p == "/myself" || p == "/project/ABC":
		reply(200, map[string]any{})
	case p == "/field":
		reply(200, []map[string]any{
			{"id": "summary", "name": "Summary"},
			{"id": "customfield_1", "name": "Factory work order key"},
			{"id": "customfield_2", "name": "Factory status"},
			{"id": "customfield_3", "name": "Factory mission"},
			{"id": "customfield_4", "name": "Factory origin"},
			{"id": "customfield_5", "name": "Factory source refs"},
		})
	case p == "/issue" && r.Method == "POST":
		f.seq++
		f.creates++
		id := strconv.Itoa(10000 + f.seq)
		fields := body["fields"].(map[string]any)
		if fields["project"].(map[string]any)["key"] != "ABC" || fields["issuetype"] == nil {
			reply(400, map[string]any{"errorMessages": []string{"bad create"}})
			return
		}
		f.issues[id] = fields
		f.statuses[id] = "To Do"
		reply(201, map[string]any{"id": id, "key": "ABC-" + strconv.Itoa(f.seq)})
	case p == "/search/jql":
		jql := body["jql"].(string)
		var out []any
		for id, fields := range f.issues {
			for _, l := range fields["labels"].([]any) {
				if strings.Contains(jql, `labels = "`+l.(string)+`"`) && strings.HasPrefix(l.(string), "goflow-") {
					out = append(out, f.issueJSON(id))
				}
			}
		}
		reply(200, map[string]any{"issues": out})
	case strings.HasPrefix(p, "/issue/"):
		rest := strings.Split(strings.TrimPrefix(p, "/issue/"), "/")
		id := rest[0]
		fields, ok := f.issues[id]
		if !ok {
			reply(404, map[string]any{"errorMessages": []string{"Issue does not exist"}})
			return
		}
		switch {
		case len(rest) == 1 && r.Method == "GET":
			reply(200, f.issueJSON(id))
		case len(rest) == 1 && r.Method == "PUT":
			if r.URL.Query().Get("notifyUsers") != "false" {
				f.t.Error("update without notifyUsers=false")
			}
			for k, v := range body["fields"].(map[string]any) {
				fields[k] = v
			}
			reply(204, nil)
		case rest[1] == "transitions" && r.Method == "GET":
			var ts []any
			for name, st := range workflow {
				if name == f.statuses[id] {
					continue
				}
				t := map[string]any{"id": "t-" + name, "name": "to " + name,
					"to": map[string]any{"name": name, "statusCategory": map[string]any{"key": st.cat}}}
				if name == "Done" {
					t["fields"] = map[string]any{"resolution": map[string]any{"required": false}}
				}
				ts = append(ts, t)
			}
			reply(200, map[string]any{"transitions": ts})
		case rest[1] == "transitions" && r.Method == "POST":
			to := strings.TrimPrefix(body["transition"].(map[string]any)["id"].(string), "t-")
			f.statuses[id] = to
			f.transitions++
			if to == "Done" {
				if res, _ := body["fields"].(map[string]any); res == nil {
					f.t.Error("done transition without resolution")
				}
			}
			reply(204, nil)
		case rest[1] == "comment" && r.Method == "GET":
			var cs []any
			for _, c := range f.comments[id] {
				cs = append(cs, map[string]any{"body": c})
			}
			reply(200, map[string]any{"comments": cs})
		case rest[1] == "comment" && r.Method == "POST":
			b, _ := json.Marshal(body["body"])
			f.comments[id] = append(f.comments[id], b)
			reply(201, map[string]any{"id": "c1"})
		}
	default:
		reply(404, nil)
	}
}

func (f *fakeJira) issueJSON(id string) map[string]any {
	fields := f.issues[id]
	n, _ := strconv.Atoi(id)
	return map[string]any{"id": id, "key": "ABC-" + strconv.Itoa(n-10000), "fields": map[string]any{
		"summary": fields["summary"], "description": fields["description"], "labels": fields["labels"],
		"updated": "2026-12-07T10:00:00.000+0000",
		"status":  map[string]any{"name": f.statuses[id], "statusCategory": map[string]any{"key": workflow[f.statuses[id]].cat}},
	}}
}

func newTestClient(t *testing.T) (*Client, *fakeJira) {
	f := &fakeJira{t: t, issues: map[string]map[string]any{}, statuses: map[string]string{}, comments: map[string][]json.RawMessage{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(Config{
		BaseURL: srv.URL + "/rest/api/3", BrowseURL: "https://acme.atlassian.net", ProjectKey: "ABC",
		Token:    func(context.Context) (string, error) { return "jira-token", nil },
		ClientID: "app-client", ClientSecret: []byte("client-secret"), WebhookSecret: []byte("hook-secret"),
		AccountID: "factory-account",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestJiraSync(t *testing.T) {
	c, f := newTestClient(t)
	ctx := context.Background()
	h, err := c.Health(ctx)
	if err != nil || h.OK || len(h.Missing) != 1 || h.Missing[0] != "Factory estimate (hours)" {
		t.Fatalf("health %+v %v", h, err)
	}
	wo := tracker.WorkOrder{ID: "wo1", Key: "GF-12", Title: "Add export", Description: "First para.\n\n<b>not markup</b> [x](http://evil)",
		AcceptanceCriteria: []string{"CSV downloads", "Header row"}, Kind: "bug", Status: "new", Origin: "manual",
		SourceRefs: []string{"doc:1#2"}, URL: "https://mc.example/work-orders/GF-12"}

	res, err := tracker.Sync(ctx, c, wo, tracker.IssueRef{}, "ev1:tracker")
	if err != nil || !res.Created || res.Ref.ID != "10001" || res.Ref.Key != "ABC-1" || res.Ref.URL != "https://acme.atlassian.net/browse/ABC-1" {
		t.Fatalf("%+v %v", res, err)
	}
	fields := f.issues["10001"]
	if fields["customfield_1"] != "GF-12" || fields["customfield_2"].(map[string]any)["value"] != "new" ||
		fields["summary"] != "GF-12: Add export" || fields["issuetype"].(map[string]any)["name"] != "Bug" {
		t.Fatalf("fields %v", fields)
	}
	// Work order text is a text node, never parsed into a link or a mark.
	var descBuf strings.Builder
	enc := json.NewEncoder(&descBuf)
	enc.SetEscapeHTML(false)
	enc.Encode(fields["description"])
	desc := descBuf.String()
	if !strings.Contains(desc, `{"text":"<b>not markup</b> [x](http://evil)","type":"text"}`) || !strings.Contains(desc, `"inlineCard"`) {
		t.Fatalf("description %s", desc)
	}
	if res.Status != tracker.StatusAlready {
		t.Fatalf("new status %s", res.Status)
	}

	// A retried create (no stored id) finds the issue by its anchor label.
	wo.Status = "in_mission"
	res, err = tracker.Sync(ctx, c, wo, tracker.IssueRef{}, "ev2:tracker")
	if err != nil || res.Created || res.Ref.ID != "10001" || f.creates != 1 {
		t.Fatalf("retry created a duplicate: %+v %v creates=%d", res, err, f.creates)
	}
	if res.Status != tracker.StatusMoved || f.statuses["10001"] != "In Progress" {
		t.Fatalf("status %s %s", res.Status, f.statuses["10001"])
	}
	// Again: already there, no transition sent.
	if out, _ := c.SetStatus(ctx, res.Ref, "in_mission", "ev3:tracker"); out != tracker.StatusAlready || f.transitions != 1 {
		t.Fatalf("%s transitions=%d", out, f.transitions)
	}
	// Field only.
	if out, _ := c.SetStatus(ctx, res.Ref, "blocked", "ev4:tracker"); out != tracker.StatusFieldOnly ||
		f.issues["10001"]["customfield_2"].(map[string]any)["value"] != "blocked" {
		t.Fatalf("blocked %s", out)
	}
	// Done carries the resolution.
	if out, _ := c.SetStatus(ctx, res.Ref, "done", "ev5:tracker"); out != tracker.StatusMoved || f.statuses["10001"] != "Done" {
		t.Fatalf("done %s", out)
	}
	if _, err := c.SetStatus(ctx, res.Ref, "nonsense", "ev6:tracker"); tracker.Classify(err) != tracker.ErrMapping {
		t.Fatalf("unmapped status: %v", err)
	}

	// Comments are posted once per delivery key.
	for i := 0; i < 2; i++ {
		if err := c.PostComment(ctx, res.Ref, "PR ready: https://gh/o/r/pull/7", "ev7:tracker"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.comments["10001"]); n != 1 {
		t.Fatalf("%d comments", n)
	}
	if txt := FlattenADF(f.comments["10001"][0]); !strings.Contains(txt, "PR ready") || !strings.HasSuffix(txt, "goflow:ev7:tracker") {
		t.Fatalf("comment %q", txt)
	}

	// Reads.
	is, err := c.GetIssue(ctx, res.Ref)
	if err != nil || is.WorkOrderKey != "GF-12" || is.Status != "Done" || !strings.Contains(is.Description, "CSV downloads") {
		t.Fatalf("%+v %v", is, err)
	}
	if missing, err := c.FindIssue(ctx, tracker.Anchor{IssueID: "99999"}); err != nil || missing != nil {
		t.Fatalf("missing by id: %+v %v", missing, err)
	}
	if _, err := c.GetIssue(ctx, tracker.IssueRef{ID: "99999"}); tracker.Classify(err) != tracker.ErrNotFound {
		t.Fatalf("not found class: %v", err)
	}
}

func hs256(t *testing.T, secret string, claims map[string]any) string {
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	c, _ := json.Marshal(claims)
	s := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(s))
	return s + "." + enc.EncodeToString(m.Sum(nil))
}

func TestJiraWebhook(t *testing.T) {
	c, _ := newTestClient(t)
	now := time.Unix(1_800_000_000, 0)
	c.cfg.Now = func() time.Time { return now }
	body := []byte(`{"timestamp":1800000000000,"webhookEvent":"jira:issue_updated","user":{"accountId":"person-1"},
	  "issue":{"id":"10001","key":"ABC-1","fields":{"summary":"New title"}},
	  "changelog":{"items":[{"field":"status","toString":"Done"},{"field":"summary","toString":"New title"},
	    {"field":"Factory status","toString":"done"},{"field":"assignee","toString":"x"}]}}`)

	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+hs256(t, "client-secret", map[string]any{"iss": "app-client", "iat": now.Unix(), "exp": now.Unix() + 180}))
	hdr.Set("X-Atlassian-Webhook-Identifier", "wh-1")
	d, err := c.VerifyWebhook(hdr, body)
	if err != nil || d.ID != "wh-1" {
		t.Fatalf("%v %+v", err, d)
	}
	changes, err := c.ParseWebhook(d)
	if err != nil || len(changes) != 3 || changes[0].Kind != tracker.ChangeStatusMovedByPerson || changes[0].Status != "Done" ||
		changes[1].Kind != tracker.ChangeTitleEdited || changes[2].Kind != tracker.ChangeFieldEditedByPerson {
		t.Fatalf("%v %+v", err, changes)
	}

	bad := []map[string]any{
		{"iss": "app-client", "iat": now.Unix() - 600, "exp": now.Unix() - 300}, // expired
		{"iss": "other-app", "iat": now.Unix(), "exp": now.Unix() + 180},        // wrong issuer
	}
	for i, cl := range bad {
		h := http.Header{}
		h.Set("Authorization", "Bearer "+hs256(t, "client-secret", cl))
		if _, err := c.VerifyWebhook(h, body); err == nil {
			t.Errorf("bad JWT %d accepted", i)
		}
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+hs256(t, "wrong-secret", map[string]any{"iss": "app-client", "iat": now.Unix(), "exp": now.Unix() + 180}))
	if _, err := c.VerifyWebhook(h, body); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("wrong secret: %v", err)
	}

	// Admin webhook HMAC.
	m := hmac.New(sha256.New, []byte("hook-secret"))
	m.Write(body)
	h = http.Header{}
	h.Set("X-Hub-Signature", "sha256="+hex.EncodeToString(m.Sum(nil)))
	if _, err := c.VerifyWebhook(h, body); err != nil {
		t.Fatal(err)
	}
	if _, err := c.VerifyWebhook(h, append(body, ' ')); !errors.Is(err, ErrBadSignature) {
		t.Fatal("tampered body accepted")
	}
	if _, err := c.VerifyWebhook(http.Header{}, body); !errors.Is(err, ErrBadSignature) {
		t.Fatal("unsigned accepted")
	}

	// The echo guard.
	echo := []byte(`{"webhookEvent":"jira:issue_updated","user":{"accountId":"factory-account"},"issue":{"id":"1"},"changelog":{"items":[{"field":"status"}]}}`)
	ch, _ := c.ParseWebhook(&tracker.Delivery{Body: echo})
	if len(ch) != 1 || ch[0].Kind != tracker.ChangeIgnored {
		t.Fatalf("echo %+v", ch)
	}
	cm := []byte(`{"webhookEvent":"comment_created","issue":{"id":"1"},"comment":{"id":"5","author":{"accountId":"p"},
	  "body":{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Looks good"}]}]}}}`)
	ch, _ = c.ParseWebhook(&tracker.Delivery{Body: cm})
	if len(ch) != 1 || ch[0].Kind != tracker.ChangeCommented || ch[0].Text != "Looks good" || ch[0].CommentID != "5" {
		t.Fatalf("comment %+v", ch)
	}
}

func TestADF(t *testing.T) {
	n := DescriptionADF(tracker.WorkOrder{Key: "GF-1", Description: "a\nb\n\nc", AcceptanceCriteria: []string{"x"}})
	raw, _ := json.Marshal(n)
	if got := FlattenADF(raw); got != "a\nb\nc\nAcceptance criteria\nx" {
		t.Fatalf("%q", got)
	}
	if FlattenADF(json.RawMessage(`"plain v2 text"`)) != "plain v2 text" || FlattenADF(nil) != "" {
		t.Fatal("flatten edge cases")
	}
	if got := cutRefs([]string{"aaaa", "bbbb", "cccc"}, 10); got != "aaaa\nbbbb" {
		t.Fatalf("%q", got)
	}
}
