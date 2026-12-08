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

/* ───────────────────────── pull requests ───────────────────────── */

// PullRequest is the subset of a GitHub pull request the factory reads.
type PullRequest struct {
	ID             int64  `json:"id"`
	NodeID         string `json:"node_id"`
	Number         int    `json:"number"`
	HTMLURL        string `json:"html_url"`
	State          string `json:"state"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	Draft          bool   `json:"draft"`
	Merged         bool   `json:"merged"`
	MergeCommitSHA string `json:"merge_commit_sha"`
	Mergeable      *bool  `json:"mergeable"`
	Head           struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"base"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// NewPullRequest opens a pull request.
type NewPullRequest struct {
	Title               string `json:"title"`
	Head                string `json:"head"`
	Base                string `json:"base"`
	Body                string `json:"body,omitempty"`
	Draft               bool   `json:"draft,omitempty"`
	MaintainerCanModify *bool  `json:"maintainer_can_modify,omitempty"`
}

// MaxTitle is the cut for pull request titles.
const MaxTitle = 200

// CreatePullRequest opens a pull request (POST /repos/{o}/{r}/pulls). The
// title is cut at MaxTitle runes and maintainer edits default to off.
func (c *Client) CreatePullRequest(ctx context.Context, owner, repo string, pr NewPullRequest) (*PullRequest, error) {
	if r := []rune(pr.Title); len(r) > MaxTitle {
		pr.Title = string(r[:MaxTitle])
	}
	if pr.MaintainerCanModify == nil {
		f := false
		pr.MaintainerCanModify = &f
	}
	var out PullRequest
	if err := c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/pulls", pr, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPullRequest reads one pull request.
func (c *Client) GetPullRequest(ctx context.Context, owner, repo string, number int) (*PullRequest, error) {
	var out PullRequest
	if err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/pulls/"+strconv.Itoa(number), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// FindPullRequest returns the open pull request whose head is branch in the
// owner's repository, or nil. Call it before every create.
func (c *Client) FindPullRequest(ctx context.Context, owner, repo, branch string) (*PullRequest, error) {
	q := url.Values{"head": {owner + ":" + branch}, "state": {"open"}, "per_page": {"100"}}
	var out []PullRequest
	if err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/pulls?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return &out[0], nil
}

// EnsurePullRequest finds the open pull request for pr.Head or opens one,
// so a retried delivery never opens two.
func (c *Client) EnsurePullRequest(ctx context.Context, owner, repo string, pr NewPullRequest) (*PullRequest, bool, error) {
	existing, err := c.FindPullRequest(ctx, owner, repo, pr.Head)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		return existing, false, nil
	}
	created, err := c.CreatePullRequest(ctx, owner, repo, pr)
	return created, err == nil, err
}

// PullRequestUpdate changes a pull request; nil fields are left alone.
type PullRequestUpdate struct {
	Title *string `json:"title,omitempty"`
	Body  *string `json:"body,omitempty"`
	State *string `json:"state,omitempty"` // "open" or "closed"
	Base  *string `json:"base,omitempty"`
}

// UpdatePullRequest patches a pull request.
func (c *Client) UpdatePullRequest(ctx context.Context, owner, repo string, number int, u PullRequestUpdate) (*PullRequest, error) {
	var out PullRequest
	if err := c.do(ctx, http.MethodPatch, repoPath(owner, repo)+"/pulls/"+strconv.Itoa(number), u, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetLabels sets the labels of an issue or pull request to exactly labels.
func (c *Client) SetLabels(ctx context.Context, owner, repo string, number int, labels []string) error {
	if labels == nil {
		labels = []string{}
	}
	return c.do(ctx, http.MethodPut, repoPath(owner, repo)+"/issues/"+strconv.Itoa(number)+"/labels",
		map[string]any{"labels": labels}, nil)
}

/* ───────────────────────── merges ───────────────────────── */

// MergeOptions merge a pull request. SHA is required: GitHub refuses the
// merge (409) when the head has moved, so only the head that was checked can
// land. There is no force option.
type MergeOptions struct {
	SHA           string `json:"sha"`
	Method        string `json:"merge_method,omitempty"` // squash (default), merge, rebase
	CommitTitle   string `json:"commit_title,omitempty"`
	CommitMessage string `json:"commit_message,omitempty"`
}

// MergeResult is GitHub's answer to a merge.
type MergeResult struct {
	SHA     string `json:"sha"`
	Merged  bool   `json:"merged"`
	Message string `json:"message"`
}

// ErrHeadSHARequired is returned by MergePullRequest without MergeOptions.SHA.
var ErrHeadSHARequired = errors.New("github: a merge must name the exact head SHA")

// ErrHeadMoved is returned when GitHub refused the merge because the head is
// no longer the SHA that was named (409).
var ErrHeadMoved = errors.New("github: head moved; merge refused")

// MergePullRequest merges a pull request at exactly opts.SHA
// (PUT /repos/{o}/{r}/pulls/{n}/merge with sha). It never forces: a moved
// head answers ErrHeadMoved and nothing merges.
func (c *Client) MergePullRequest(ctx context.Context, owner, repo string, number int, opts MergeOptions) (*MergeResult, error) {
	if !isSHA(opts.SHA) {
		return nil, ErrHeadSHARequired
	}
	if opts.Method == "" {
		opts.Method = "squash"
	}
	var out MergeResult
	err := c.do(ctx, http.MethodPut, repoPath(owner, repo)+"/pulls/"+strconv.Itoa(number)+"/merge", opts, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusConflict {
		return nil, fmt.Errorf("%w: %s", ErrHeadMoved, ae.Message)
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MergeBranch merges head into base with the merge endpoint
// (POST /repos/{o}/{r}/merges): a checkpoint into a mission branch, or main
// into one. It returns "" when base already contains head (204).
func (c *Client) MergeBranch(ctx context.Context, owner, repo, base, head, message string) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	err := c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/merges",
		map[string]string{"base": base, "head": head, "commit_message": message}, &out)
	return out.SHA, err
}

// EnqueuePullRequest adds a pull request to the merge queue at
// expectedHeadOID (GraphQL enqueuePullRequest): GitHub refuses it when the
// branch moved. It returns the queue entry's id and state.
func (c *Client) EnqueuePullRequest(ctx context.Context, pullRequestNodeID, expectedHeadOID string) (id, state string, err error) {
	if !isSHA(expectedHeadOID) {
		return "", "", ErrHeadSHARequired
	}
	var out struct {
		EnqueuePullRequest struct {
			MergeQueueEntry struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"mergeQueueEntry"`
		} `json:"enqueuePullRequest"`
	}
	err = c.GraphQL(ctx, `mutation($pr: ID!, $oid: GitObjectID!) {
  enqueuePullRequest(input: {pullRequestId: $pr, expectedHeadOid: $oid}) { mergeQueueEntry { id state } }
}`, map[string]any{"pr": pullRequestNodeID, "oid": expectedHeadOID}, &out)
	e := out.EnqueuePullRequest.MergeQueueEntry
	return e.ID, e.State, err
}

func isSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

/* ───────────────────────── commit statuses ───────────────────────── */

// Status is a commit status.
type Status struct {
	State       string `json:"state"` // error, failure, pending, success
	TargetURL   string `json:"target_url,omitempty"`
	Description string `json:"description,omitempty"` // GitHub cuts at 140
	Context     string `json:"context"`
}

// CreateStatus posts a commit status on sha.
func (c *Client) CreateStatus(ctx context.Context, owner, repo, sha string, s Status) error {
	if !isSHA(sha) {
		return fmt.Errorf("github: %q is not a commit SHA", sha)
	}
	switch s.State {
	case "error", "failure", "pending", "success":
	default:
		return fmt.Errorf("github: status state %q", s.State)
	}
	if r := []rune(s.Description); len(r) > 140 {
		s.Description = string(r[:139]) + "…"
	}
	return c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/statuses/"+sha, s, nil)
}

/* ───────────────────────── comments ───────────────────────── */

// Comment is an issue (pull request conversation) comment.
type Comment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	User      struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
}

// ListComments lists the newest comments of an issue or pull request (up to
// 100, oldest first as GitHub returns them).
func (c *Client) ListComments(ctx context.Context, owner, repo string, number int) ([]Comment, error) {
	var out []Comment
	// The newest page: GitHub sorts ascending, so ask for "since" nothing
	// and the last page via per_page=100 (enough for one mission).
	err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/issues/"+strconv.Itoa(number)+"/comments?per_page=100", nil, &out)
	return out, err
}

// CreateComment posts a comment.
func (c *Client) CreateComment(ctx context.Context, owner, repo string, number int, body string) (*Comment, error) {
	var out Comment
	err := c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/issues/"+strconv.Itoa(number)+"/comments",
		map[string]string{"body": body}, &out)
	return &out, err
}

// UpdateComment edits a comment in place.
func (c *Client) UpdateComment(ctx context.Context, owner, repo string, id int64, body string) (*Comment, error) {
	var out Comment
	err := c.do(ctx, http.MethodPatch, repoPath(owner, repo)+"/issues/comments/"+strconv.FormatInt(id, 10),
		map[string]string{"body": body}, &out)
	return &out, err
}

// Marker is the hidden HTML comment that identifies a factory comment.
func Marker(id string) string { return "<!-- goflow:" + id + " -->" }

// UpsertMarkedComment keeps exactly one comment carrying Marker(id): it edits
// the existing one or posts a new one. A retried delivery never posts twice.
func (c *Client) UpsertMarkedComment(ctx context.Context, owner, repo string, number int, id, body string) (*Comment, error) {
	marker := Marker(id)
	full := strings.TrimRight(body, "\n") + "\n\n" + marker
	comments, err := c.ListComments(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	for _, cm := range comments {
		if strings.Contains(cm.Body, marker) {
			if cm.Body == full {
				return &cm, nil
			}
			return c.UpdateComment(ctx, owner, repo, cm.ID, full)
		}
	}
	return c.CreateComment(ctx, owner, repo, number, full)
}

// ReviewRound is one submitted review round, summarised on the pull request.
type ReviewRound struct {
	Round    int
	Reviewer string // display name; never a token
	Outcome  string // "approved", "changes requested", "commented"
	Threads  int    // open review threads
	Summary  string // the reviewer's note, escaped by the caller if needed
	URL      string // the review in the console
}

// PostReviewSummary posts the single summary comment of one review round
// (one comment per submitted round). Posting the same round
// again updates that comment instead of adding another.
func (c *Client) PostReviewSummary(ctx context.Context, owner, repo string, number int, r ReviewRound) (*Comment, error) {
	if r.Round <= 0 {
		return nil, errors.New("github: review round must be positive")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Review round %d: %s\n\n", r.Round, r.Outcome)
	if r.Reviewer != "" {
		fmt.Fprintf(&b, "Reviewer: %s\n\n", r.Reviewer)
	}
	if r.Threads > 0 {
		fmt.Fprintf(&b, "Open threads: %d\n\n", r.Threads)
	}
	if s := strings.TrimSpace(r.Summary); s != "" {
		for _, line := range strings.Split(s, "\n") {
			b.WriteString("> " + line + "\n")
		}
		b.WriteString("\n")
	}
	if r.URL != "" {
		fmt.Fprintf(&b, "[Open the review](%s)\n", r.URL)
	}
	return c.UpsertMarkedComment(ctx, owner, repo, number, "review-round-"+strconv.Itoa(r.Round), b.String())
}
