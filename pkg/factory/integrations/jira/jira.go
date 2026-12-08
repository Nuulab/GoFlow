// Package jira is GoFlow Factory's Jira Cloud adapter: work orders mirrored
// as issues through the Jira REST API v3, statuses moved by transition, ADF
// comments posted once per delivery, and webhooks verified on the raw body.
// It implements tracker.Tracker.
//
// The factory fields are custom fields found by exact name at start; the
// anchor is the label "<prefix><work order key>" and the remote id is Jira's
// numeric id, never its key; descriptions are built as ADF nodes so work
// order text is never parsed as markup; a transition is sent only when the
// issue is not already in the target status, and a comment ends with a
// marker the adapter looks for before posting; webhooks are verified by the
// OAuth app's HS256 JWT or the admin webhook's X-Hub-Signature HMAC, and the
// factory's own account is ignored.
package jira

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/integrations/tracker"
)

// TokenSource returns an OAuth 2.0 (3LO) access token. It has the shape of
// pkg/connect's Manager.TokenSource.
type TokenSource func(ctx context.Context) (string, error)

// Config configures one Jira link (one project on one site).
type Config struct {
	// BaseURL is the REST v3 root: for an OAuth app
	// "https://api.atlassian.com/ex/jira/<cloudid>/rest/api/3", for an API
	// token "https://<site>.atlassian.net/rest/api/3".
	BaseURL string
	// BrowseURL builds issue links ("https://<site>.atlassian.net"); optional.
	BrowseURL string
	// ProjectKey is the linked Jira project ("ABC").
	ProjectKey string

	// Auth: Token (OAuth bearer) or Email + APIToken (Basic).
	Token    TokenSource
	Email    string
	APIToken string

	Mapping tracker.Mapping // default tracker.DefaultJiraMapping()

	// Webhooks: ClientSecret (and ClientID, checked as the JWT issuer when
	// set) for OAuth app webhooks; WebhookSecret for admin webhooks.
	ClientID      string
	ClientSecret  []byte
	WebhookSecret []byte
	// AccountID is the factory's own Atlassian account: its changes are echoes.
	AccountID string

	// SetPriority sends the mapped priority (off by default: the field is not
	// on every screen).
	SetPriority bool
	HTTP        *http.Client
	Now         func() time.Time
}

// Client is a Jira Cloud tracker.
type Client struct {
	cfg Config

	mu     sync.Mutex
	fields map[string]string // factory field ("status") -> Jira field id ("customfield_10050")
}

var _ tracker.Tracker = (*Client)(nil)

// New returns a Client.
func New(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" || cfg.ProjectKey == "" {
		return nil, errors.New("jira: BaseURL and ProjectKey are required")
	}
	if cfg.Token == nil && (cfg.Email == "" || cfg.APIToken == "") {
		return nil, errors.New("jira: set Token, or Email and APIToken")
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Mapping.Status == nil {
		cfg.Mapping = tracker.DefaultJiraMapping()
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Client{cfg: cfg}, nil
}

// Kind is tracker.KindJira.
func (c *Client) Kind() tracker.Kind { return tracker.KindJira }

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if c.cfg.Token != nil {
		tok, err := c.cfg.Token(ctx)
		if err != nil {
			return &tracker.Error{Class: tracker.ErrAuth, Detail: "token: " + err.Error()}
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	} else {
		req.SetBasicAuth(c.cfg.Email, c.cfg.APIToken)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return &tracker.Error{Class: tracker.ErrRetryable, Detail: err.Error()}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode/100 != 2 {
		var ra time.Duration
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			ra = time.Duration(s) * time.Second
		}
		return tracker.HTTPError(resp.StatusCode, ra, method+" "+path+": "+jiraMessage(data))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func jiraMessage(data []byte) string {
	var e struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	if json.Unmarshal(data, &e) == nil {
		parts := append([]string{}, e.ErrorMessages...)
		for k, v := range e.Errors {
			parts = append(parts, k+": "+v)
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

/* ───────────────────────── fields ───────────────────────── */

// DiscoverFields maps the factory fields to Jira field ids by exact name
// (GET /field) and returns the names it could not find. Mapping.Fields
// values that already look like ids ("customfield_…") are kept as they are.
func (c *Client) DiscoverFields(ctx context.Context) (missing []string, err error) {
	var all []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/field", nil, &all); err != nil {
		return nil, err
	}
	byName := map[string]string{}
	for _, f := range all {
		byName[f.Name] = f.ID
	}
	found := map[string]string{}
	for factoryField, name := range c.cfg.Mapping.Fields {
		switch {
		case strings.HasPrefix(name, "customfield_"):
			found[factoryField] = name
		case byName[name] != "":
			found[factoryField] = byName[name]
		default:
			missing = append(missing, name)
		}
	}
	c.mu.Lock()
	c.fields = found
	c.mu.Unlock()
	return missing, nil
}

func (c *Client) fieldIDs(ctx context.Context) (map[string]string, error) {
	c.mu.Lock()
	f := c.fields
	c.mu.Unlock()
	if f != nil {
		return f, nil
	}
	if _, err := c.DiscoverFields(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fields, nil
}

// Health checks the credentials, the project and the factory fields.
func (c *Client) Health(ctx context.Context) (tracker.Health, error) {
	if err := c.do(ctx, http.MethodGet, "/myself", nil, nil); err != nil {
		return tracker.Health{Detail: err.Error()}, err
	}
	if err := c.do(ctx, http.MethodGet, "/project/"+url.PathEscape(c.cfg.ProjectKey), nil, nil); err != nil {
		return tracker.Health{Detail: err.Error()}, err
	}
	missing, err := c.DiscoverFields(ctx)
	if err != nil {
		return tracker.Health{Detail: err.Error()}, err
	}
	h := tracker.Health{OK: len(missing) == 0, Missing: missing}
	if !h.OK {
		h.Detail = "missing Jira fields: " + strings.Join(missing, ", ")
	}
	return h, nil
}

/* ───────────────────────── issues ───────────────────────── */

type jiraIssue struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields struct {
		Summary     string          `json:"summary"`
		Description json.RawMessage `json:"description"`
		Labels      []string        `json:"labels"`
		Updated     string          `json:"updated"`
		Status      struct {
			ID             string `json:"id"`
			Name           string `json:"name"`
			StatusCategory struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		} `json:"status"`
	} `json:"fields"`
}

const issueFields = "summary,description,labels,status,updated"

func (c *Client) toIssue(j jiraIssue) *tracker.Issue {
	is := &tracker.Issue{
		IssueRef:    tracker.IssueRef{ID: j.ID, Key: j.Key, URL: c.browse(j.Key)},
		Title:       j.Fields.Summary,
		Description: FlattenADF(j.Fields.Description),
		Status:      j.Fields.Status.Name,
		StatusType:  j.Fields.Status.StatusCategory.Key,
		Labels:      j.Fields.Labels,
	}
	prefix := c.cfg.Mapping.AnchorLabel("")
	for _, l := range j.Fields.Labels {
		if k, ok := strings.CutPrefix(l, prefix); ok && k != "" {
			is.WorkOrderKey = k
		}
	}
	if t, err := time.Parse("2006-01-02T15:04:05.000-0700", j.Fields.Updated); err == nil {
		is.UpdatedAt = t
	}
	return is
}

func (c *Client) browse(key string) string {
	if c.cfg.BrowseURL == "" || key == "" {
		return ""
	}
	return strings.TrimRight(c.cfg.BrowseURL, "/") + "/browse/" + key
}

// GetIssue reads one issue by id.
func (c *Client) GetIssue(ctx context.Context, ref tracker.IssueRef) (*tracker.Issue, error) {
	var j jiraIssue
	if err := c.do(ctx, http.MethodGet, "/issue/"+url.PathEscape(ref.ID)+"?fields="+issueFields, nil, &j); err != nil {
		return nil, err
	}
	return c.toIssue(j), nil
}

// FindIssue looks up by id, else by the anchor label
// (POST /search/jql with labels = "<anchor>").
func (c *Client) FindIssue(ctx context.Context, a tracker.Anchor) (*tracker.Issue, error) {
	if a.IssueID != "" {
		is, err := c.GetIssue(ctx, tracker.IssueRef{ID: a.IssueID})
		if tracker.Classify(err) == tracker.ErrNotFound {
			return nil, nil
		}
		return is, err
	}
	if a.WorkOrderKey == "" {
		return nil, errors.New("jira: empty anchor")
	}
	var res struct {
		Issues []jiraIssue `json:"issues"`
	}
	jql := fmt.Sprintf(`project = %s AND labels = %s`, jqlQuote(c.cfg.ProjectKey), jqlQuote(c.cfg.Mapping.AnchorLabel(a.WorkOrderKey)))
	if err := c.do(ctx, http.MethodPost, "/search/jql", map[string]any{
		"jql": jql, "fields": strings.Split(issueFields, ","), "maxResults": 2,
	}, &res); err != nil {
		return nil, err
	}
	if len(res.Issues) == 0 {
		return nil, nil
	}
	return c.toIssue(res.Issues[0]), nil
}

func jqlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (c *Client) issueFieldsFor(ctx context.Context, wo tracker.WorkOrder, create bool) (map[string]any, error) {
	ids, err := c.fieldIDs(ctx)
	if err != nil {
		return nil, err
	}
	summary := wo.Key + ": " + wo.Title
	if r := []rune(summary); len(r) > 255 {
		summary = string(r[:255])
	}
	f := map[string]any{
		"summary":     summary,
		"description": DescriptionADF(wo),
	}
	if create {
		f["project"] = map[string]string{"key": c.cfg.ProjectKey}
		typ := c.cfg.Mapping.IssueType[wo.Kind]
		if typ == "" {
			typ = c.cfg.Mapping.IssueType[""]
		}
		if typ == "" {
			typ = "Task"
		}
		f["issuetype"] = map[string]string{"name": typ}
		f["labels"] = []string{c.cfg.Mapping.Label(), c.cfg.Mapping.AnchorLabel(wo.Key)}
	}
	if p := c.cfg.Mapping.Priority[wo.Priority]; c.cfg.SetPriority && p != "" {
		f["priority"] = map[string]string{"name": p}
	}
	set := func(name string, v any) {
		if id := ids[name]; id != "" {
			f[id] = v
		}
	}
	if create {
		set("key", wo.Key)
	}
	if wo.Status != "" {
		set("status", map[string]string{"value": wo.Status})
	}
	set("mission", wo.MissionKey)
	if wo.Origin != "" {
		set("origin", map[string]string{"value": wo.Origin})
	}
	if len(wo.SourceRefs) > 0 {
		set("source_refs", cutRefs(wo.SourceRefs, 32767))
	}
	if wo.EstimateHours > 0 {
		set("estimate_hours", wo.EstimateHours)
	}
	return f, nil
}

// cutRefs joins references one per line, cut at the last whole reference
// under max characters.
func cutRefs(refs []string, max int) string {
	var b strings.Builder
	for _, r := range refs {
		if b.Len()+len(r)+1 > max {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(r)
	}
	return b.String()
}

// CreateIssue creates the issue (POST /issue). Call FindIssue first, or use
// tracker.Sync, which does.
func (c *Client) CreateIssue(ctx context.Context, wo tracker.WorkOrder, _ tracker.DeliveryKey) (tracker.IssueRef, error) {
	f, err := c.issueFieldsFor(ctx, wo, true)
	if err != nil {
		return tracker.IssueRef{}, err
	}
	var out struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := c.do(ctx, http.MethodPost, "/issue", map[string]any{"fields": f}, &out); err != nil {
		return tracker.IssueRef{}, err
	}
	return tracker.IssueRef{ID: out.ID, Key: out.Key, URL: c.browse(out.Key)}, nil
}

// UpdateIssue sets the issue's fields to the work order's values
// (PUT /issue/{id}?notifyUsers=false). Setting to value makes a retry safe.
func (c *Client) UpdateIssue(ctx context.Context, ref tracker.IssueRef, wo tracker.WorkOrder, _ tracker.DeliveryKey) error {
	f, err := c.issueFieldsFor(ctx, wo, false)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPut, "/issue/"+url.PathEscape(ref.ID)+"?notifyUsers=false", map[string]any{"fields": f}, nil)
}

type transition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		StatusCategory struct {
			Key string `json:"key"`
		} `json:"statusCategory"`
	} `json:"to"`
	Fields map[string]json.RawMessage `json:"fields"`
}

// SetStatus writes the factory status field, then moves the workflow when
// the mapping says so: it reads the issue's status and its transitions, sends
// nothing when the issue is already at the target, and answers Unmapped when
// no transition reaches it.
func (c *Client) SetStatus(ctx context.Context, ref tracker.IssueRef, status string, _ tracker.DeliveryKey) (tracker.StatusOutcome, error) {
	target, ok := c.cfg.Mapping.TargetFor(status)
	if !ok {
		return "", &tracker.Error{Class: tracker.ErrMapping, Detail: "no Jira mapping for status " + status}
	}
	ids, err := c.fieldIDs(ctx)
	if err != nil {
		return "", err
	}
	if id := ids["status"]; id != "" {
		if err := c.do(ctx, http.MethodPut, "/issue/"+url.PathEscape(ref.ID)+"?notifyUsers=false",
			map[string]any{"fields": map[string]any{id: map[string]string{"value": status}}}, nil); err != nil {
			return "", err
		}
	}
	if target.FieldOnly {
		return tracker.StatusFieldOnly, nil
	}
	cur, err := c.GetIssue(ctx, ref)
	if err != nil {
		return "", err
	}
	var tr struct {
		Transitions []transition `json:"transitions"`
	}
	if err := c.do(ctx, http.MethodGet, "/issue/"+url.PathEscape(ref.ID)+"/transitions?expand=transitions.fields", nil, &tr); err != nil {
		return "", err
	}
	states := []tracker.RemoteState{{ID: "current", Name: cur.Status, Type: cur.StatusType}}
	for _, t := range tr.Transitions {
		states = append(states, tracker.RemoteState{ID: t.ID, Name: t.To.Name, Type: t.To.StatusCategory.Key})
	}
	pick, ok := target.Pick(states)
	if !ok {
		return tracker.StatusUnmapped, nil
	}
	if pick.ID == "current" || strings.EqualFold(pick.Name, cur.Status) {
		return tracker.StatusAlready, nil
	}
	body := map[string]any{"transition": map[string]string{"id": pick.ID}}
	for _, t := range tr.Transitions {
		if t.ID == pick.ID && target.Resolution != "" {
			if _, onScreen := t.Fields["resolution"]; onScreen {
				body["fields"] = map[string]any{"resolution": map[string]string{"name": target.Resolution}}
			}
		}
	}
	if err := c.do(ctx, http.MethodPost, "/issue/"+url.PathEscape(ref.ID)+"/transitions", body, nil); err != nil {
		return "", err
	}
	return tracker.StatusMoved, nil
}

// PostComment posts an ADF comment ending with the delivery marker, unless
// one of the last 20 comments already carries it.
func (c *Client) PostComment(ctx context.Context, ref tracker.IssueRef, body string, key tracker.DeliveryKey) error {
	var list struct {
		Comments []struct {
			Body json.RawMessage `json:"body"`
		} `json:"comments"`
	}
	path := "/issue/" + url.PathEscape(ref.ID) + "/comment"
	if err := c.do(ctx, http.MethodGet, path+"?orderBy=-created&maxResults=20", nil, &list); err != nil {
		return err
	}
	marker := key.Marker()
	for _, cm := range list.Comments {
		if strings.Contains(FlattenADF(cm.Body), marker) {
			return nil
		}
	}
	return c.do(ctx, http.MethodPost, path, map[string]any{"body": CommentADF(body, marker)}, nil)
}

/* ───────────────────────── webhooks ───────────────────────── */

// Webhook errors.
var (
	ErrBadSignature = errors.New("jira webhook: bad signature")
	ErrStale        = errors.New("jira webhook: token expired or not yet valid")
)

// VerifyWebhook checks a delivery: an OAuth app webhook's
// "Authorization: Bearer <JWT>" (HS256 with the client secret; exp and iat
// with 60 s skew; iss = ClientID when set), or an admin webhook's
// "X-Hub-Signature: sha256=<hex>" HMAC of the raw body.
func (c *Client) VerifyWebhook(h http.Header, body []byte) (*tracker.Delivery, error) {
	switch {
	case strings.HasPrefix(h.Get("Authorization"), "Bearer ") && len(c.cfg.ClientSecret) > 0:
		if err := verifyHS256(strings.TrimPrefix(h.Get("Authorization"), "Bearer "), c.cfg.ClientSecret, c.cfg.ClientID, c.cfg.Now()); err != nil {
			return nil, err
		}
	case h.Get("X-Hub-Signature") != "" && len(c.cfg.WebhookSecret) > 0:
		if !verifyHMACHeader(c.cfg.WebhookSecret, body, h.Get("X-Hub-Signature")) {
			return nil, ErrBadSignature
		}
	default:
		return nil, ErrBadSignature
	}
	return &tracker.Delivery{ID: h.Get("X-Atlassian-Webhook-Identifier"), Header: h, Body: body}, nil
}

type webhookPayload struct {
	Timestamp    int64  `json:"timestamp"`
	WebhookEvent string `json:"webhookEvent"`
	User         struct {
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	} `json:"user"`
	Issue     jiraIssue `json:"issue"`
	Changelog struct {
		Items []struct {
			Field      string `json:"field"`
			FieldID    string `json:"fieldId"`
			FromString string `json:"fromString"`
			ToString   string `json:"toString"`
		} `json:"items"`
	} `json:"changelog"`
	Comment struct {
		ID     string          `json:"id"`
		Body   json.RawMessage `json:"body"`
		Author struct {
			AccountID   string `json:"accountId"`
			DisplayName string `json:"displayName"`
		} `json:"author"`
	} `json:"comment"`
}

// ParseWebhook turns a verified delivery into changes. A status a person
// moved is reported, never applied; changes by AccountID are ignored.
func (c *Client) ParseWebhook(d *tracker.Delivery) ([]tracker.Change, error) {
	var p webhookPayload
	if err := json.Unmarshal(d.Body, &p); err != nil {
		return nil, fmt.Errorf("jira webhook: %w", err)
	}
	at := time.UnixMilli(p.Timestamp)
	base := tracker.Change{IssueID: p.Issue.ID, IssueKey: p.Issue.Key, Actor: p.User.AccountID, At: at}
	if p.User.AccountID != "" && p.User.AccountID == c.cfg.AccountID {
		base.Kind, base.Reason = tracker.ChangeIgnored, "echo of the factory's own account"
		return []tracker.Change{base}, nil
	}
	factoryFields := map[string]bool{}
	for _, name := range c.cfg.Mapping.Fields {
		factoryFields[name] = true
	}
	switch p.WebhookEvent {
	case "jira:issue_created":
		ch := base
		ch.Kind, ch.Title, ch.Text = tracker.ChangeCreated, p.Issue.Fields.Summary, FlattenADF(p.Issue.Fields.Description)
		return []tracker.Change{ch}, nil
	case "jira:issue_deleted":
		ch := base
		ch.Kind = tracker.ChangeDeleted
		return []tracker.Change{ch}, nil
	case "jira:issue_updated":
		var out []tracker.Change
		for _, it := range p.Changelog.Items {
			ch := base
			switch {
			case it.Field == "status":
				ch.Kind, ch.Status = tracker.ChangeStatusMovedByPerson, it.ToString
			case it.Field == "summary":
				ch.Kind, ch.Title = tracker.ChangeTitleEdited, it.ToString
			case it.Field == "description":
				ch.Kind, ch.Text = tracker.ChangeDescriptionEdited, FlattenADF(p.Issue.Fields.Description)
			case factoryFields[it.Field]:
				ch.Kind, ch.Field = tracker.ChangeFieldEditedByPerson, it.Field
			default:
				continue
			}
			out = append(out, ch)
		}
		if len(out) == 0 {
			ch := base
			ch.Kind, ch.Reason = tracker.ChangeIgnored, "no tracked field changed"
			out = append(out, ch)
		}
		return out, nil
	case "comment_created", "comment_updated":
		ch := base
		ch.Actor = p.Comment.Author.AccountID
		ch.CommentID, ch.Text = p.Comment.ID, FlattenADF(p.Comment.Body)
		ch.Kind = tracker.ChangeCommented
		if ch.Actor == c.cfg.AccountID || strings.Contains(ch.Text, "goflow:") {
			ch.Kind, ch.Reason = tracker.ChangeIgnored, "the factory's own comment"
		}
		return []tracker.Change{ch}, nil
	}
	base.Kind, base.Reason = tracker.ChangeIgnored, "event "+p.WebhookEvent
	return []tracker.Change{base}, nil
}

/* ───────────────────────── crypto helpers ───────────────────────── */

func verifyHS256(token string, secret []byte, issuer string, now time.Time) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ErrBadSignature
	}
	var hdr struct {
		Alg string `json:"alg"`
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(hb, &hdr) != nil || hdr.Alg != "HS256" {
		return ErrBadSignature
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmacEqual(secret, []byte(parts[0]+"."+parts[1]), sig) {
		return ErrBadSignature
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrBadSignature
	}
	var claims struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
		Iat int64  `json:"iat"`
	}
	if json.Unmarshal(cb, &claims) != nil {
		return ErrBadSignature
	}
	const skew = 60
	if claims.Exp == 0 || now.Unix() > claims.Exp+skew || claims.Iat > now.Unix()+skew {
		return ErrStale
	}
	if issuer != "" && claims.Iss != issuer {
		return ErrBadSignature
	}
	return nil
}
