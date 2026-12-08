// Package deploy reads what GoFlow Factory's environments are running: the
// deployment status and health of each environment, the revision it
// actually serves (from its version endpoint), and links for people. It
// never deploys: no adapter here can change a resource, and the Kubernetes
// and Fly.io adapters refuse any HTTP method but GET at the transport.
//
// Each target reports status, health, the served revision and links, under
// the rule "verified means served": a deployment counts only when the
// environment's version endpoint reports its SHA or a descendant, and an
// endpoint that answers anything that is not a SHA is unknown, never
// verified. Adapters: a generic HTTP version endpoint (custom targets),
// Kubernetes (API server REST with a bearer token: a Deployment's rollout
// and image tag), Fly.io (Machines API) and Railway (GraphQL).
//
// The package does not depend on the factory root.
package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Kind names a deploy target.
type Kind string

const (
	KindCustom     Kind = "custom"
	KindKubernetes Kind = "kubernetes"
	KindFly        Kind = "fly"
	KindRailway    Kind = "railway"
)

// Environment is one deploy environment of a project. Target holds names
// and ids only (namespace, deployment, app, service ids), never a credential.
type Environment struct {
	Project    string            `json:"project"`
	Name       string            `json:"name"` // dev, uat, prod
	URL        string            `json:"url,omitempty"`
	HealthURL  string            `json:"health_url,omitempty"`
	VersionURL string            `json:"version_url,omitempty"`
	Target     map[string]string `json:"target,omitempty"`
	// GitHubEnvironment and DeploymentURL are shown as links when set.
	GitHubEnvironment string `json:"github_environment,omitempty"`
	DeploymentURL     string `json:"deployment_url,omitempty"`
}

// State is a deployment's state.
type State string

const (
	StatePending    State = "pending"
	StateInProgress State = "in_progress"
	StateSuccess    State = "success"
	StateFailure    State = "failure"
	StateInactive   State = "inactive"
	StateStopped    State = "stopped"
	StateUnknown    State = "unknown"
)

// Status is an environment's latest deployment as the target reports it.
type Status struct {
	State         State     `json:"state"`
	SHA           string    `json:"sha,omitempty"`
	Image         string    `json:"image,omitempty"`
	ImageTag      string    `json:"image_tag,omitempty"`
	ImageDigest   string    `json:"image_digest,omitempty"`
	Replicas      int       `json:"replicas"`
	ReadyReplicas int       `json:"ready_replicas"`
	Detail        string    `json:"detail,omitempty"` // release, revision or rollout
	ObservedAt    time.Time `json:"observed_at"`
}

// HealthState is an environment's health.
type HealthState string

const (
	Healthy   HealthState = "healthy"
	Unhealthy HealthState = "unhealthy"
	Unknown   HealthState = "unknown"
)

// Health is the result of a health read.
type Health struct {
	State      HealthState   `json:"state"`
	HTTPStatus int           `json:"http_status,omitempty"`
	Latency    time.Duration `json:"latency,omitempty"`
	Detail     string        `json:"detail,omitempty"`
	ObservedAt time.Time     `json:"observed_at"`
}

// ServedRevision is what an environment actually serves.
type ServedRevision struct {
	SHA        string    `json:"sha,omitempty"`       // "" when unreadable
	Migration  string    `json:"migration,omitempty"` // the newest applied migration
	ObservedAt time.Time `json:"observed_at"`
}

// Link is a link for people.
type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// DeployTarget reads one deploy target. It never deploys and never holds a
// credential that can.
type DeployTarget interface {
	Kind() Kind
	// Status is the latest deployment of env as the target reports it.
	Status(ctx context.Context, env Environment) (Status, error)
	// Health reads env's health URL, plus the target's own signal where the
	// adapter has one.
	Health(ctx context.Context, env Environment) (Health, error)
	// ServedRevision reads env's version endpoint through the public edge,
	// with no special token.
	ServedRevision(ctx context.Context, env Environment) (ServedRevision, error)
	// Links for people: the environment, the deployment, the console.
	Links(env Environment) []Link
}

// Errors, by class.
var (
	ErrUnreachable   = errors.New("deploy: target unreachable")        // retried
	ErrForbidden     = errors.New("deploy: status credential refused") // an escalation
	ErrNotConfigured = errors.New("deploy: environment not configured")
	ErrReadOnly      = errors.New("deploy: adapters are read-only")
)

func classify(status int, what string) error {
	switch {
	case status == 401 || status == 403:
		return fmt.Errorf("%w: %s answered %d", ErrForbidden, what, status)
	case status == 404:
		return fmt.Errorf("%w: %s not found", ErrNotConfigured, what)
	default:
		return fmt.Errorf("%w: %s answered %d", ErrUnreachable, what, status)
	}
}

/* ───────────────────────── shared readers ───────────────────────── */

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// ValidSHA reports whether s looks like a commit SHA (7 to 64 lower hex).
func ValidSHA(s string) bool { return shaRe.MatchString(s) }

func defaultClient(hc *http.Client) *http.Client {
	if hc != nil {
		return hc
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// ReadServedRevision GETs versionURL and reads the served SHA and migration.
// It accepts a JSON object (keys sha, commit, git_sha, revision, version;
// migration, migration_version, schema_version; nested under "build" too) or
// a plain-text SHA. Anything that is not a SHA yields SHA "" (unknown).
func ReadServedRevision(ctx context.Context, hc *http.Client, versionURL string, now time.Time) (ServedRevision, error) {
	out := ServedRevision{ObservedAt: now}
	if versionURL == "" {
		return out, fmt.Errorf("%w: no version_url", ErrNotConfigured)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionURL, nil)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := defaultClient(hc).Do(req)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return out, fmt.Errorf("%w: version endpoint answered %d", ErrUnreachable, resp.StatusCode)
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	sha, mig := parseVersion(data)
	if ValidSHA(sha) {
		out.SHA = sha
	}
	out.Migration = mig
	return out, nil
}

func parseVersion(data []byte) (sha, migration string) {
	var m map[string]any
	if json.Unmarshal(data, &m) == nil {
		pick := func(obj map[string]any, keys ...string) string {
			for _, k := range keys {
				if v, ok := obj[k]; ok {
					switch t := v.(type) {
					case string:
						return strings.ToLower(strings.TrimSpace(t))
					case float64:
						return fmt.Sprintf("%.0f", t)
					}
				}
			}
			return ""
		}
		shaKeys := []string{"sha", "commit", "git_sha", "commit_sha", "revision", "version"}
		migKeys := []string{"migration", "migration_version", "schema_version", "db_version"}
		sha, migration = pick(m, shaKeys...), pick(m, migKeys...)
		if b, ok := m["build"].(map[string]any); ok {
			if sha == "" {
				sha = pick(b, shaKeys...)
			}
			if migration == "" {
				migration = pick(b, migKeys...)
			}
		}
		return sha, migration
	}
	return strings.ToLower(strings.TrimSpace(string(data))), ""
}

// CheckHealth GETs healthURL: 2xx (and 3xx, which the client follows) is
// healthy, anything else unhealthy, no answer unknown.
func CheckHealth(ctx context.Context, hc *http.Client, healthURL string, now func() time.Time) (Health, error) {
	h := Health{State: Unknown, ObservedAt: now()}
	if healthURL == "" {
		return h, fmt.Errorf("%w: no health_url", ErrNotConfigured)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return h, fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}
	start := now()
	resp, err := defaultClient(hc).Do(req)
	if err != nil {
		h.Detail = err.Error()
		return h, nil
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	h.HTTPStatus, h.Latency = resp.StatusCode, now().Sub(start)
	if resp.StatusCode/100 == 2 {
		h.State = Healthy
	} else {
		h.State, h.Detail = Unhealthy, fmt.Sprintf("health answered %d", resp.StatusCode)
	}
	return h, nil
}

// VerifyState is the outcome of a served check.
type VerifyState string

const (
	VerifyVerified   VerifyState = "verified"
	VerifyUnverified VerifyState = "unverified"
	VerifyUnknown    VerifyState = "unknown"
)

// Verify decides whether served is the deployed SHA or a descendant of it.
// isAncestor(ancestor, descendant) answers git ancestry (from a mirror); it
// may be nil when only an exact match counts. An unreadable served SHA is
// unknown, never verified.
func Verify(served ServedRevision, deployedSHA string, isAncestor func(ancestor, descendant string) (bool, error)) (VerifyState, error) {
	if served.SHA == "" || !ValidSHA(deployedSHA) {
		return VerifyUnknown, nil
	}
	if strings.HasPrefix(deployedSHA, served.SHA) || strings.HasPrefix(served.SHA, deployedSHA) {
		return VerifyVerified, nil
	}
	if isAncestor == nil {
		return VerifyUnverified, nil
	}
	ok, err := isAncestor(deployedSHA, served.SHA)
	if err != nil {
		return VerifyUnknown, err
	}
	if ok {
		return VerifyVerified, nil
	}
	return VerifyUnverified, nil
}

// readOnly is a RoundTripper that refuses every method but GET and HEAD, so
// an adapter cannot change anything even by mistake.
type readOnly struct{ next http.RoundTripper }

func (r readOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return nil, fmt.Errorf("%w: %s refused", ErrReadOnly, req.Method)
	}
	next := r.next
	if next == nil {
		next = http.DefaultTransport
	}
	return next.RoundTrip(req)
}

// readOnlyClient wraps hc's transport in readOnly.
func readOnlyClient(hc *http.Client) *http.Client {
	c := *defaultClient(hc)
	c.Transport = readOnly{next: c.Transport}
	return &c
}

func baseLinks(env Environment) []Link {
	var l []Link
	if env.URL != "" {
		l = append(l, Link{Label: env.Name + " environment", URL: env.URL})
	}
	if env.DeploymentURL != "" {
		l = append(l, Link{Label: "Deployment", URL: env.DeploymentURL})
	}
	return l
}

/* ───────────────────────── generic HTTP target ───────────────────────── */

// HTTPTarget is the generic adapter (custom targets): status, health and the
// served revision all come from the environment's own endpoints.
type HTTPTarget struct {
	HTTP *http.Client
	Now  func() time.Time
}

func nowFn(f func() time.Time) func() time.Time {
	if f != nil {
		return f
	}
	return time.Now
}

func (t *HTTPTarget) Kind() Kind { return KindCustom }

// Status is success with the served SHA when the version endpoint answers a
// SHA, unknown otherwise.
func (t *HTTPTarget) Status(ctx context.Context, env Environment) (Status, error) {
	sr, err := t.ServedRevision(ctx, env)
	st := Status{State: StateUnknown, ObservedAt: sr.ObservedAt, Detail: "from the version endpoint"}
	if err != nil {
		return st, err
	}
	if sr.SHA != "" {
		st.State, st.SHA = StateSuccess, sr.SHA
	}
	return st, nil
}

func (t *HTTPTarget) Health(ctx context.Context, env Environment) (Health, error) {
	return CheckHealth(ctx, t.HTTP, env.HealthURL, nowFn(t.Now))
}

func (t *HTTPTarget) ServedRevision(ctx context.Context, env Environment) (ServedRevision, error) {
	return ReadServedRevision(ctx, t.HTTP, env.VersionURL, nowFn(t.Now)())
}

func (t *HTTPTarget) Links(env Environment) []Link { return baseLinks(env) }
