// Package linear is GoFlow Factory's Linear adapter: work orders mirrored as
// Linear issues through the GraphQL API, statuses moved by workflow state,
// comments posted once per delivery, and webhooks verified with
// Linear-Signature. It implements tracker.Tracker.
//
// Linear has no custom fields, so the factory data rides on one anchor
// attachment per issue (URL "<console origin>/work-orders/<key>", metadata
// status, mission, estimate_hours, work_order_id) and on labels; states are
// picked by type then name; descriptions are Markdown with HTML stripped and
// work order text in block quotes; a comment ends with an HTML-comment
// marker the adapter looks for first; webhooks are checked with the HMAC of
// the raw body and a 60 s freshness window, and changes made by the app
// itself are ignored.
package linear

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/integrations/tracker"
)

// DefaultEndpoint is Linear's GraphQL API.
const DefaultEndpoint = "https://api.linear.app/graphql"

// TokenSource returns an OAuth access token or a personal API key
// ("lin_api_…", sent without "Bearer").
type TokenSource func(ctx context.Context) (string, error)

// Config configures one Linear link (a team, optionally one project).
type Config struct {
	Endpoint  string // default DefaultEndpoint
	TeamID    string
	ProjectID string // optional
	Token     TokenSource
	Mapping   tracker.Mapping // default tracker.DefaultLinearMapping()
	// AnchorBaseURL is the console's origin: the anchor attachment URL is
	// AnchorBaseURL + "/work-orders/" + key.
	AnchorBaseURL string
	// WebhookSecret is the application's signing secret.
	WebhookSecret []byte
	// AppActorID is the app user's id (actor=app): its changes are echoes.
	AppActorID string
	HTTP       *http.Client
	Now        func() time.Time
}

// Client is a Linear tracker.
type Client struct {
	cfg Config

	mu     sync.Mutex
	states []tracker.RemoteState
	labels map[string]string // name -> id
}

var _ tracker.Tracker = (*Client)(nil)

// New returns a Client.
func New(cfg Config) (*Client, error) {
	if cfg.TeamID == "" || cfg.Token == nil || cfg.AnchorBaseURL == "" {
		return nil, errors.New("linear: TeamID, Token and AnchorBaseURL are required")
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = DefaultEndpoint
	}
	if cfg.Mapping.Status == nil {
		cfg.Mapping = tracker.DefaultLinearMapping()
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.AnchorBaseURL = strings.TrimRight(cfg.AnchorBaseURL, "/")
	return &Client{cfg: cfg, labels: map[string]string{}}, nil
}

// Kind is tracker.KindLinear.
func (c *Client) Kind() tracker.Kind { return tracker.KindLinear }

// AnchorURL is the anchor attachment URL of a work order key.
func (c *Client) AnchorURL(key string) string { return c.cfg.AnchorBaseURL + "/work-orders/" + key }

// Query runs one GraphQL document and decodes data into out.
func (c *Client) Query(ctx context.Context, query string, vars map[string]any, out any) error {
	tok, err := c.cfg.Token(ctx)
	if err != nil {
		return &tracker.Error{Class: tracker.ErrAuth, Detail: "token: " + err.Error()}
	}
	b, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	if strings.HasPrefix(tok, "lin_api_") {
		req.Header.Set("Authorization", tok)
	} else {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return &tracker.Error{Class: tracker.ErrRetryable, Detail: err.Error()}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var gr struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(data, &gr)
	if len(gr.Errors) > 0 {
		e := gr.Errors[0]
		te := &tracker.Error{Status: resp.StatusCode, Detail: e.Message}
		switch strings.ToUpper(e.Extensions.Code) {
		case "RATELIMITED":
			te.Class = tracker.ErrRetryable
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
				te.RetryAfter = time.Duration(s) * time.Second
			}
		case "AUTHENTICATION_ERROR", "FORBIDDEN":
			te.Class = tracker.ErrAuth
		default:
			switch {
			case strings.Contains(strings.ToLower(e.Message), "not found"):
				te.Class = tracker.ErrNotFound
			case resp.StatusCode >= 500:
				te.Class = tracker.ErrRetryable
			default:
				te.Class = tracker.ErrPermanent
			}
		}
		return te
	}
	if resp.StatusCode/100 != 2 {
		return tracker.HTTPError(resp.StatusCode, 0, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(gr.Data, out)
	}
	return nil
}

/* ───────────────────────── states and labels ───────────────────────── */

// States returns the team's workflow states (cached; Refresh clears it).
func (c *Client) States(ctx context.Context) ([]tracker.RemoteState, error) {
	c.mu.Lock()
	st := c.states
	c.mu.Unlock()
	if st != nil {
		return st, nil
	}
	var out struct {
		WorkflowStates struct {
			Nodes []struct {
				ID, Name, Type string
				Position       float64
			} `json:"nodes"`
		} `json:"workflowStates"`
	}
	if err := c.Query(ctx, `query($team: ID!) { workflowStates(filter: {team: {id: {eq: $team}}}) { nodes { id name type position } } }`,
		map[string]any{"team": c.cfg.TeamID}, &out); err != nil {
		return nil, err
	}
	for _, n := range out.WorkflowStates.Nodes {
		st = append(st, tracker.RemoteState{ID: n.ID, Name: n.Name, Type: n.Type})
	}
	c.mu.Lock()
	c.states = st
	c.mu.Unlock()
	return st, nil
}

// Refresh drops the cached states and labels.
func (c *Client) Refresh() {
	c.mu.Lock()
	c.states, c.labels = nil, map[string]string{}
	c.mu.Unlock()
}

// EnsureLabels returns the ids of the named team labels, creating any that
// are missing.
func (c *Client) EnsureLabels(ctx context.Context, names ...string) (map[string]string, error) {
	out := map[string]string{}
	var missing []string
	c.mu.Lock()
	for _, n := range names {
		if id, ok := c.labels[n]; ok {
			out[n] = id
		} else {
			missing = append(missing, n)
		}
	}
	c.mu.Unlock()
	if len(missing) == 0 {
		return out, nil
	}
	var found struct {
		IssueLabels struct {
			Nodes []struct{ ID, Name string } `json:"nodes"`
		} `json:"issueLabels"`
	}
	if err := c.Query(ctx, `query($team: ID!, $names: [String!]) { issueLabels(filter: {team: {id: {eq: $team}}, name: {in: $names}}) { nodes { id name } } }`,
		map[string]any{"team": c.cfg.TeamID, "names": missing}, &found); err != nil {
		return nil, err
	}
	have := map[string]string{}
	for _, n := range found.IssueLabels.Nodes {
		have[n.Name] = n.ID
	}
	for _, name := range missing {
		id := have[name]
		if id == "" {
			var created struct {
				IssueLabelCreate struct {
					IssueLabel struct{ ID string } `json:"issueLabel"`
				} `json:"issueLabelCreate"`
			}
			if err := c.Query(ctx, `mutation($input: IssueLabelCreateInput!) { issueLabelCreate(input: $input) { success issueLabel { id } } }`,
				map[string]any{"input": map[string]any{"name": name, "teamId": c.cfg.TeamID}}, &created); err != nil {
				return nil, err
			}
			id = created.IssueLabelCreate.IssueLabel.ID
		}
		out[name] = id
		c.mu.Lock()
		c.labels[name] = id
		c.mu.Unlock()
	}
	return out, nil
}

// Health checks the token, the team's states and that every mapped status
// has a reachable state.
func (c *Client) Health(ctx context.Context) (tracker.Health, error) {
	c.Refresh()
	states, err := c.States(ctx)
	if err != nil {
		return tracker.Health{Detail: err.Error()}, err
	}
	var missing []string
	for status, t := range c.cfg.Mapping.Status {
		if t.FieldOnly {
			continue
		}
		if _, ok := t.Pick(states); !ok {
			missing = append(missing, "state for "+status)
		}
	}
	h := tracker.Health{OK: len(missing) == 0, Missing: missing}
	if !h.OK {
		h.Detail = "unmapped: " + strings.Join(missing, ", ")
	}
	return h, nil
}

/* ───────────────────────── issues ───────────────────────── */

const issueSelection = `id identifier url title description updatedAt
  state { id name type } labels { nodes { id name } } attachments { nodes { url } }`

type linearIssue struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	UpdatedAt   time.Time `json:"updatedAt"`
	State       struct {
		ID, Name, Type string
	} `json:"state"`
	Labels struct {
		Nodes []struct{ ID, Name string } `json:"nodes"`
	} `json:"labels"`
	Attachments struct {
		Nodes []struct{ URL string } `json:"nodes"`
	} `json:"attachments"`
}

func (c *Client) toIssue(l linearIssue) *tracker.Issue {
	is := &tracker.Issue{
		IssueRef:    tracker.IssueRef{ID: l.ID, Key: l.Identifier, URL: l.URL},
		Title:       l.Title,
		Description: l.Description,
		Status:      l.State.Name,
		StatusType:  l.State.Type,
		UpdatedAt:   l.UpdatedAt,
	}
	for _, n := range l.Labels.Nodes {
		is.Labels = append(is.Labels, n.Name)
	}
	prefix := c.cfg.AnchorBaseURL + "/work-orders/"
	for _, a := range l.Attachments.Nodes {
		if k, ok := strings.CutPrefix(a.URL, prefix); ok {
			is.WorkOrderKey = k
		}
	}
	return is
}

func (c *Client) getIssue(ctx context.Context, id string) (*linearIssue, error) {
	var out struct {
		Issue *linearIssue `json:"issue"`
	}
	if err := c.Query(ctx, `query($id: String!) { issue(id: $id) { `+issueSelection+` } }`, map[string]any{"id": id}, &out); err != nil {
		return nil, err
	}
	if out.Issue == nil {
		return nil, &tracker.Error{Class: tracker.ErrNotFound, Detail: "issue " + id}
	}
	return out.Issue, nil
}

// GetIssue reads one issue.
func (c *Client) GetIssue(ctx context.Context, ref tracker.IssueRef) (*tracker.Issue, error) {
	l, err := c.getIssue(ctx, ref.ID)
	if err != nil {
		return nil, err
	}
	return c.toIssue(*l), nil
}

// FindIssue looks up by id, else by the anchor attachment URL
// (attachmentsForURL).
func (c *Client) FindIssue(ctx context.Context, a tracker.Anchor) (*tracker.Issue, error) {
	if a.IssueID != "" {
		is, err := c.GetIssue(ctx, tracker.IssueRef{ID: a.IssueID})
		if tracker.Classify(err) == tracker.ErrNotFound {
			return nil, nil
		}
		return is, err
	}
	var out struct {
		AttachmentsForURL struct {
			Nodes []struct {
				Issue linearIssue `json:"issue"`
			} `json:"nodes"`
		} `json:"attachmentsForURL"`
	}
	if err := c.Query(ctx, `query($url: String!) { attachmentsForURL(url: $url) { nodes { issue { `+issueSelection+` } } } }`,
		map[string]any{"url": c.AnchorURL(a.WorkOrderKey)}, &out); err != nil {
		return nil, err
	}
	if len(out.AttachmentsForURL.Nodes) == 0 {
		return nil, nil
	}
	return c.toIssue(out.AttachmentsForURL.Nodes[0].Issue), nil
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// quote strips HTML and puts text in a Markdown block quote, so pasted
// markup cannot render as a link or an image.
func quote(s string) string {
	s = htmlTag.ReplaceAllString(s, "")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// Description renders a work order as Markdown for Linear.
func Description(wo tracker.WorkOrder) string {
	var b strings.Builder
	if strings.TrimSpace(wo.Description) != "" {
		b.WriteString(quote(wo.Description) + "\n\n")
	}
	if len(wo.AcceptanceCriteria) > 0 {
		b.WriteString("**Acceptance criteria**\n\n")
		for _, a := range wo.AcceptanceCriteria {
			b.WriteString(quote(a) + "\n\n")
		}
	}
	if len(wo.SourceRefs) > 0 {
		b.WriteString("**Sources**\n\n")
		for _, r := range wo.SourceRefs {
			b.WriteString("- `" + strings.ReplaceAll(r, "`", "'") + "`\n")
		}
		b.WriteString("\n")
	}
	if wo.URL != "" {
		b.WriteString("Work order " + wo.Key + ": " + wo.URL + "\n")
	}
	return strings.TrimSpace(b.String())
}

func (c *Client) priority(p string) (int, bool) {
	v, ok := c.cfg.Mapping.Priority[p]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

// attach writes the anchor attachment (same URL, same attachment: a set).
func (c *Client) attach(ctx context.Context, issueID string, wo tracker.WorkOrder, status string) error {
	sub := status
	if wo.MissionKey != "" {
		sub += " · " + wo.MissionKey
	}
	meta := map[string]any{"status": status, "mission": wo.MissionKey, "work_order_id": wo.ID}
	if wo.EstimateHours > 0 {
		meta["estimate_hours"] = wo.EstimateHours
	}
	return c.Query(ctx, `mutation($input: AttachmentCreateInput!) { attachmentCreate(input: $input) { success } }`,
		map[string]any{"input": map[string]any{
			"issueId": issueID, "url": c.AnchorURL(wo.Key), "title": wo.Key, "subtitle": sub, "metadata": meta,
		}}, nil)
}

// CreateIssue creates the issue and its anchor attachment. Call FindIssue
// first, or use tracker.Sync, which does.
func (c *Client) CreateIssue(ctx context.Context, wo tracker.WorkOrder, _ tracker.DeliveryKey) (tracker.IssueRef, error) {
	labels, err := c.EnsureLabels(ctx, c.cfg.Mapping.Label())
	if err != nil {
		return tracker.IssueRef{}, err
	}
	input := map[string]any{
		"teamId": c.cfg.TeamID, "title": wo.Key + ": " + wo.Title, "description": Description(wo),
		"labelIds": []string{labels[c.cfg.Mapping.Label()]},
	}
	if c.cfg.ProjectID != "" {
		input["projectId"] = c.cfg.ProjectID
	}
	if p, ok := c.priority(wo.Priority); ok {
		input["priority"] = p
	}
	var out struct {
		IssueCreate struct {
			Success bool `json:"success"`
			Issue   struct {
				ID, Identifier, URL string
			} `json:"issue"`
		} `json:"issueCreate"`
	}
	if err := c.Query(ctx, `mutation($input: IssueCreateInput!) { issueCreate(input: $input) { success issue { id identifier url } } }`,
		map[string]any{"input": input}, &out); err != nil {
		return tracker.IssueRef{}, err
	}
	is := out.IssueCreate.Issue
	if !out.IssueCreate.Success || is.ID == "" {
		return tracker.IssueRef{}, &tracker.Error{Class: tracker.ErrPermanent, Detail: "issueCreate did not succeed"}
	}
	ref := tracker.IssueRef{ID: is.ID, Key: is.Identifier, URL: is.URL}
	if err := c.attach(ctx, ref.ID, wo, wo.Status); err != nil {
		return ref, err
	}
	return ref, nil
}

// UpdateIssue sets title, description and priority, and rewrites the anchor.
func (c *Client) UpdateIssue(ctx context.Context, ref tracker.IssueRef, wo tracker.WorkOrder, _ tracker.DeliveryKey) error {
	input := map[string]any{"title": wo.Key + ": " + wo.Title, "description": Description(wo)}
	if p, ok := c.priority(wo.Priority); ok {
		input["priority"] = p
	}
	if err := c.Query(ctx, `mutation($id: String!, $input: IssueUpdateInput!) { issueUpdate(id: $id, input: $input) { success } }`,
		map[string]any{"id": ref.ID, "input": input}, nil); err != nil {
		return err
	}
	return c.attach(ctx, ref.ID, wo, wo.Status)
}

// SetStatus writes the status on the anchor attachment, keeps the status
// label (goflow:blocked) in step, and moves the workflow state when the
// mapping says so and the issue is not already there.
func (c *Client) SetStatus(ctx context.Context, ref tracker.IssueRef, status string, _ tracker.DeliveryKey) (tracker.StatusOutcome, error) {
	target, ok := c.cfg.Mapping.TargetFor(status)
	if !ok {
		return "", &tracker.Error{Class: tracker.ErrMapping, Detail: "no Linear mapping for status " + status}
	}
	cur, err := c.getIssue(ctx, ref.ID)
	if err != nil {
		return "", err
	}
	is := c.toIssue(*cur)
	if err := c.attach(ctx, ref.ID, tracker.WorkOrder{Key: is.WorkOrderKey}, status); err != nil {
		return "", err
	}

	// Status labels: the target's label on, every other status label off.
	statusLabels := map[string]bool{}
	for _, t := range c.cfg.Mapping.Status {
		if t.Label != "" {
			statusLabels[t.Label] = true
		}
	}
	var labelIDs []string
	changed := false
	hasTarget := false
	for _, n := range cur.Labels.Nodes {
		if statusLabels[n.Name] && n.Name != target.Label {
			changed = true
			continue
		}
		if n.Name == target.Label {
			hasTarget = true
		}
		labelIDs = append(labelIDs, n.ID)
	}
	if target.Label != "" && !hasTarget {
		ids, err := c.EnsureLabels(ctx, target.Label)
		if err != nil {
			return "", err
		}
		labelIDs = append(labelIDs, ids[target.Label])
		changed = true
	}
	input := map[string]any{}
	if changed {
		input["labelIds"] = append([]string{}, labelIDs...)
	}

	outcome := tracker.StatusFieldOnly
	if !target.FieldOnly {
		states, err := c.States(ctx)
		if err != nil {
			return "", err
		}
		pick, ok := target.Pick(states)
		switch {
		case !ok:
			outcome = tracker.StatusUnmapped
		case pick.ID == cur.State.ID:
			outcome = tracker.StatusAlready
		default:
			input["stateId"] = pick.ID
			outcome = tracker.StatusMoved
		}
	}
	if len(input) > 0 {
		if err := c.Query(ctx, `mutation($id: String!, $input: IssueUpdateInput!) { issueUpdate(id: $id, input: $input) { success } }`,
			map[string]any{"id": ref.ID, "input": input}, nil); err != nil {
			return "", err
		}
	}
	return outcome, nil
}

// CommentMarker is the HTML comment a factory comment ends with (Linear keeps
// HTML comments out of the rendered view).
func CommentMarker(key tracker.DeliveryKey) string { return "<!-- " + key.Marker() + " -->" }

// PostComment posts a Markdown comment once per key: it reads the last 20
// comments and skips on a marker match.
func (c *Client) PostComment(ctx context.Context, ref tracker.IssueRef, body string, key tracker.DeliveryKey) error {
	var out struct {
		Issue struct {
			Comments struct {
				Nodes []struct{ Body string } `json:"nodes"`
			} `json:"comments"`
		} `json:"issue"`
	}
	if err := c.Query(ctx, `query($id: String!) { issue(id: $id) { comments(last: 20) { nodes { body } } } }`,
		map[string]any{"id": ref.ID}, &out); err != nil {
		return err
	}
	marker := CommentMarker(key)
	for _, n := range out.Issue.Comments.Nodes {
		if strings.Contains(n.Body, marker) {
			return nil
		}
	}
	full := htmlTag.ReplaceAllString(strings.TrimSpace(body), "") + "\n\n" + marker
	return c.Query(ctx, `mutation($input: CommentCreateInput!) { commentCreate(input: $input) { success } }`,
		map[string]any{"input": map[string]any{"issueId": ref.ID, "body": full}}, nil)
}

/* ───────────────────────── webhooks ───────────────────────── */

// Webhook errors.
var (
	ErrBadSignature = errors.New("linear webhook: bad Linear-Signature")
	ErrStale        = errors.New("linear webhook: webhookTimestamp outside 60 s (replay?)")
)

// VerifyWebhook checks Linear-Signature (hex HMAC-SHA256 of the raw body with
// the signing secret, constant time) and that webhookTimestamp is within 60 s
// of now. Answer Linear 200 for every delivery you store: it counts any other
// status, 202 included, as a failure.
func (c *Client) VerifyWebhook(h http.Header, body []byte) (*tracker.Delivery, error) {
	if len(c.cfg.WebhookSecret) == 0 {
		return nil, ErrBadSignature
	}
	sig, err := hex.DecodeString(h.Get("Linear-Signature"))
	m := hmac.New(sha256.New, c.cfg.WebhookSecret)
	m.Write(body)
	if err != nil || !hmac.Equal(sig, m.Sum(nil)) {
		return nil, ErrBadSignature
	}
	var ts struct {
		WebhookTimestamp int64 `json:"webhookTimestamp"`
	}
	if json.Unmarshal(body, &ts) != nil || ts.WebhookTimestamp == 0 {
		return nil, ErrStale
	}
	if d := c.cfg.Now().Sub(time.UnixMilli(ts.WebhookTimestamp)); d > time.Minute || d < -time.Minute {
		return nil, ErrStale
	}
	return &tracker.Delivery{ID: h.Get("Linear-Delivery"), Header: h, Body: body}, nil
}

type webhookPayload struct {
	Action string `json:"action"` // create, update, remove
	Type   string `json:"type"`   // Issue, Comment, IssueLabel
	Actor  struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"actor"`
	CreatedAt time.Time `json:"createdAt"`
	Data      struct {
		ID          string `json:"id"`
		Identifier  string `json:"identifier"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Body        string `json:"body"`
		IssueID     string `json:"issueId"`
		UserID      string `json:"userId"`
		State       struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"state"`
	} `json:"data"`
	UpdatedFrom map[string]json.RawMessage `json:"updatedFrom"`
}

// ParseWebhook turns a verified delivery into changes. A state a person
// moved is reported, never applied; the app's own changes are ignored.
func (c *Client) ParseWebhook(d *tracker.Delivery) ([]tracker.Change, error) {
	var p webhookPayload
	if err := json.Unmarshal(d.Body, &p); err != nil {
		return nil, fmt.Errorf("linear webhook: %w", err)
	}
	base := tracker.Change{IssueID: p.Data.ID, IssueKey: p.Data.Identifier, Actor: p.Actor.ID, At: p.CreatedAt}
	if p.Actor.ID != "" && p.Actor.ID == c.cfg.AppActorID {
		base.Kind, base.Reason = tracker.ChangeIgnored, "echo of the factory app"
		return []tracker.Change{base}, nil
	}
	switch p.Type {
	case "Issue":
		switch p.Action {
		case "create":
			base.Kind, base.Title, base.Text = tracker.ChangeCreated, p.Data.Title, p.Data.Description
			return []tracker.Change{base}, nil
		case "remove":
			base.Kind = tracker.ChangeDeleted
			return []tracker.Change{base}, nil
		case "update":
			var out []tracker.Change
			if _, ok := p.UpdatedFrom["stateId"]; ok {
				ch := base
				ch.Kind, ch.Status = tracker.ChangeStatusMovedByPerson, p.Data.State.Name
				out = append(out, ch)
			}
			if _, ok := p.UpdatedFrom["title"]; ok {
				ch := base
				ch.Kind, ch.Title = tracker.ChangeTitleEdited, p.Data.Title
				out = append(out, ch)
			}
			if _, ok := p.UpdatedFrom["description"]; ok {
				ch := base
				ch.Kind, ch.Text = tracker.ChangeDescriptionEdited, p.Data.Description
				out = append(out, ch)
			}
			if _, ok := p.UpdatedFrom["labelIds"]; ok {
				ch := base
				ch.Kind, ch.Field = tracker.ChangeFieldEditedByPerson, "labels"
				out = append(out, ch)
			}
			if len(out) == 0 {
				base.Kind, base.Reason = tracker.ChangeIgnored, "no tracked field changed"
				out = append(out, base)
			}
			return out, nil
		}
	case "Comment":
		base.IssueID, base.IssueKey, base.CommentID, base.Text = p.Data.IssueID, "", p.Data.ID, p.Data.Body
		if p.Action == "create" || p.Action == "update" {
			base.Kind = tracker.ChangeCommented
			if strings.Contains(p.Data.Body, "<!-- goflow:") {
				base.Kind, base.Reason = tracker.ChangeIgnored, "the factory's own comment"
			}
			return []tracker.Change{base}, nil
		}
	}
	base.Kind, base.Reason = tracker.ChangeIgnored, p.Type+" "+p.Action
	return []tracker.Change{base}, nil
}
