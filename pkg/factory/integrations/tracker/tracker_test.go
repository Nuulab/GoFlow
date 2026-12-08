package tracker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestSyncWithFake(t *testing.T) {
	f := NewFake()
	ctx := context.Background()
	wo := WorkOrder{ID: "1", Key: "GF-1", Title: "T", Status: "new"}
	res, err := Sync(ctx, f, wo, IssueRef{}, "e1:tracker")
	if err != nil || !res.Created || res.Status != StatusAlready {
		t.Fatalf("%+v %v", res, err)
	}
	// A lost id: found by anchor, not re-created.
	wo.Title, wo.Status = "T2", "in_mission"
	res2, err := Sync(ctx, f, wo, IssueRef{}, "e2:tracker")
	if err != nil || res2.Created || res2.Ref.ID != res.Ref.ID {
		t.Fatalf("%+v %v", res2, err)
	}
	is, _ := f.GetIssue(ctx, res.Ref)
	if is.Title != "T2" || is.Status != "In Progress" || f.FieldStatus(res.Ref.ID) != "in_mission" {
		t.Fatalf("%+v", is)
	}
	if out, _ := f.SetStatus(ctx, res.Ref, "blocked", "e3"); out != StatusFieldOnly {
		t.Fatal(out)
	}
	if _, err := f.SetStatus(ctx, res.Ref, "bogus", "e4"); Classify(err) != ErrMapping {
		t.Fatal(err)
	}
	_ = f.PostComment(ctx, res.Ref, "hi", "e5")
	_ = f.PostComment(ctx, res.Ref, "hi", "e5")
	if len(f.Comments[res.Ref.ID]) != 1 {
		t.Fatal("duplicate comment")
	}
	if _, err := Sync(ctx, f, WorkOrder{}, IssueRef{}, "x"); err == nil {
		t.Fatal("keyless work order synced")
	}
}

func TestPickAndClassify(t *testing.T) {
	states := []RemoteState{{"1", "Todo", "unstarted"}, {"2", "In Progress", "started"}, {"3", "In Review", "started"}}
	if s, _ := (Target{Types: []string{"started"}, Names: []string{"In Review"}}).Pick(states); s.ID != "3" {
		t.Fatal(s)
	}
	if s, _ := (Target{Types: []string{"started"}}).Pick(states); s.ID != "2" {
		t.Fatal(s)
	}
	if _, ok := (Target{Types: []string{"completed"}}).Pick(states); ok {
		t.Fatal("picked a missing type")
	}
	for status, class := range map[int]ErrorClass{429: ErrRetryable, 503: ErrRetryable, 401: ErrAuth, 403: ErrAuth, 404: ErrNotFound, 400: ErrPermanent} {
		if c := HTTPError(status, 0, "").Class; c != class {
			t.Errorf("%d -> %s", status, c)
		}
	}
	if Classify(errors.New("x")) != ErrPermanent {
		t.Fatal("unclassified")
	}
	m := DefaultJiraMapping()
	if m.AnchorLabel("GF-1") != "goflow-GF-1" || m.Label() != "factory" {
		t.Fatal(m.AnchorLabel("GF-1"))
	}
	if DeliveryKey("42:tracker").Marker() != "goflow:42:tracker" {
		t.Fatal("marker")
	}
}

func TestFakeWebhook(t *testing.T) {
	f := NewFake()
	f.Secret = []byte("s")
	body, _ := json.Marshal(FakeChange{DeliveryID: "d1", Changes: []Change{{Kind: ChangeCommented, IssueID: "fake-1", Text: "hi"}}})
	m := hmac.New(sha256.New, f.Secret)
	m.Write(body)
	h := http.Header{}
	h.Set("X-Goflow-Signature", hex.EncodeToString(m.Sum(nil)))
	d, err := f.VerifyWebhook(h, body)
	if err != nil || d.ID != "d1" {
		t.Fatal(err)
	}
	ch, _ := f.ParseWebhook(d)
	if len(ch) != 1 || ch[0].Text != "hi" {
		t.Fatal(ch)
	}
	h.Set("X-Goflow-Signature", "00")
	if _, err := f.VerifyWebhook(h, body); err == nil {
		t.Fatal("bad signature accepted")
	}
}
