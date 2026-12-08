package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// QAGateCheck is the check run name the receipt is reported under.
const QAGateCheck = "goflow/qa-gate"

// CheckRun is a GitHub check run (create, update, read).
type CheckRun struct {
	ID          int64           `json:"id,omitempty"`
	Name        string          `json:"name,omitempty"`
	HeadSHA     string          `json:"head_sha,omitempty"`
	Status      string          `json:"status,omitempty"`     // queued, in_progress, completed
	Conclusion  string          `json:"conclusion,omitempty"` // success, failure, ...
	ExternalID  string          `json:"external_id,omitempty"`
	DetailsURL  string          `json:"details_url,omitempty"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
	Output      *CheckRunOutput `json:"output,omitempty"`
	HTMLURL     string          `json:"html_url,omitempty"`
	App         *struct {
		ID int64 `json:"id"`
	} `json:"app,omitempty"`
}

// CheckRunOutput is the visible part of a check run.
type CheckRunOutput struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Text    string `json:"text,omitempty"`
}

// MaxSummary is GitHub's limit for output.summary.
const MaxSummary = 65535

func (cr *CheckRun) validate() error {
	switch cr.Conclusion {
	case "", "success", "failure":
	case "neutral", "skipped", "action_required", "cancelled", "timed_out", "stale":
		// The gate is never neutral, skipped or action_required.
		if cr.Name == QAGateCheck {
			return fmt.Errorf("github: %s may only conclude success or failure, not %q", QAGateCheck, cr.Conclusion)
		}
	default:
		return fmt.Errorf("github: check run conclusion %q", cr.Conclusion)
	}
	if cr.Conclusion != "" {
		cr.Status = "completed"
	}
	if cr.Output != nil && len(cr.Output.Summary) > MaxSummary {
		cr.Output.Summary = truncateUTF8(cr.Output.Summary, MaxSummary-40) + "\n\n… (cut; see details)"
	}
	return nil
}

// CreateCheckRun creates a check run (POST /repos/{o}/{r}/check-runs). It
// needs an App installation token.
func (c *Client) CreateCheckRun(ctx context.Context, owner, repo string, cr CheckRun) (*CheckRun, error) {
	if cr.Name == "" || !isSHA(cr.HeadSHA) {
		return nil, errors.New("github: a check run needs a name and a head SHA")
	}
	if err := cr.validate(); err != nil {
		return nil, err
	}
	var out CheckRun
	if err := c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/check-runs", cr, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateCheckRun updates a check run
// (PATCH /repos/{o}/{r}/check-runs/{id}). head_sha cannot change.
func (c *Client) UpdateCheckRun(ctx context.Context, owner, repo string, id int64, cr CheckRun) (*CheckRun, error) {
	if err := cr.validate(); err != nil {
		return nil, err
	}
	cr.HeadSHA, cr.ID = "", 0
	var out CheckRun
	if err := c.do(ctx, http.MethodPatch, repoPath(owner, repo)+"/check-runs/"+strconv.FormatInt(id, 10), cr, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListCheckRuns lists the check runs on sha, filtered by name and app id when
// given (the reconcile read).
func (c *Client) ListCheckRuns(ctx context.Context, owner, repo, sha, name string, appID int64) ([]CheckRun, error) {
	q := url.Values{"per_page": {"100"}}
	if name != "" {
		q.Set("check_name", name)
	}
	if appID != 0 {
		q.Set("app_id", strconv.FormatInt(appID, 10))
	}
	var out struct {
		CheckRuns []CheckRun `json:"check_runs"`
	}
	if err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/commits/"+url.PathEscape(sha)+"/check-runs?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out.CheckRuns, nil
}

// ReceiptCheck is what a QA receipt says, as the check run reports it. It is
// the package's own type so the adapter does not depend on the factory root;
// pkg/factory's Receipt maps onto it field by field.
type ReceiptCheck struct {
	ReceiptID       string
	HeadSHA         string
	Verdict         string // "pass" or anything else (a failure)
	Checks          []ReceiptCheckLine
	KeyID           string
	Signature       string // base64
	StatementSHA256 string
	DetailsURL      string // the receipt in the console
	// Decision, when set, is the head's merge decision: "permit" (success),
	// "defer" (in_progress: waiting for a person) or "deny" (failure).
	Decision string
	Reason   string // the defer reason or the deny mismatches
}

// ReceiptCheckLine is one check of a receipt.
type ReceiptCheckLine struct {
	Name       string
	Status     string // pass, fail, error, skipped, not_required
	DurationMs int64
}

// ReceiptCheckRun builds the goflow/qa-gate check run for a receipt:
// external_id is the receipt id, the title is the verdict
// (or the decision), the summary has one line per check, then the statement
// hash and the signature with its key id so a person can verify offline. It
// is never neutral or skipped: success only for a passing receipt whose
// decision (if any) is permit; in_progress for defer; failure otherwise.
func ReceiptCheckRun(r ReceiptCheck) CheckRun {
	cr := CheckRun{Name: QAGateCheck, HeadSHA: r.HeadSHA, ExternalID: r.ReceiptID, DetailsURL: r.DetailsURL}
	pass := r.Verdict == "pass"
	title := "Verdict: " + r.Verdict
	switch {
	case !pass:
		cr.Conclusion, title = "failure", "Not merging: receipt "+r.Verdict
	case r.Decision == "" || r.Decision == "permit":
		cr.Conclusion = "success"
	case r.Decision == "defer":
		cr.Status, title = "in_progress", "Waiting for review: "+r.Reason
	default:
		cr.Conclusion, title = "failure", "Not merging: "+r.Reason
	}
	var b strings.Builder
	b.WriteString("| Check | Result | Time |\n|---|---|---|\n")
	for _, ch := range r.Checks {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", escapeCell(ch.Name), escapeCell(ch.Status),
			(time.Duration(ch.DurationMs) * time.Millisecond).Round(time.Millisecond))
	}
	b.WriteString("\n")
	if r.StatementSHA256 != "" {
		fmt.Fprintf(&b, "Statement SHA-256: `%s`\n\n", r.StatementSHA256)
	}
	if r.Signature != "" {
		fmt.Fprintf(&b, "Signature (key `%s`): `%s`\n", r.KeyID, r.Signature)
	}
	cr.Output = &CheckRunOutput{Title: title, Summary: b.String()}
	return cr
}

// PublishReceipt writes the receipt's check run on its head. Each call is a
// new check run (GitHub evaluates the newest run of a name on a head), so an
// older run is never edited to pass. When a run with the same external id
// and the same outcome already exists (a retried delivery) it is returned
// instead.
func (c *Client) PublishReceipt(ctx context.Context, owner, repo string, appID int64, r ReceiptCheck) (*CheckRun, error) {
	want := ReceiptCheckRun(r)
	runs, err := c.ListCheckRuns(ctx, owner, repo, r.HeadSHA, QAGateCheck, appID)
	if err != nil && !IsNotFound(err) {
		return nil, err
	}
	if len(runs) > 0 {
		newest := runs[0]
		if newest.ExternalID == want.ExternalID && newest.Conclusion == want.Conclusion &&
			(want.Conclusion != "" || newest.Status == want.Status) {
			return &newest, nil
		}
	}
	return c.CreateCheckRun(ctx, owner, repo, want)
}

func escapeCell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s)
}

func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}
