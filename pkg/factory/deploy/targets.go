package deploy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TokenSource returns a read-only bearer token.
type TokenSource func(ctx context.Context) (string, error)

func getJSON(ctx context.Context, hc *http.Client, u, token, what string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return classify(resp.StatusCode, what)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// splitImage splits "registry/repo:tag@sha256:…" into tag and digest.
func splitImage(image string) (tag, digest string) {
	if i := strings.Index(image, "@"); i >= 0 {
		image, digest = image[:i], image[i+1:]
	}
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		tag = image[i+1:]
	}
	return tag, digest
}

/* ───────────────────────── Kubernetes ───────────────────────── */

// Kubernetes reads a Deployment through the API server's REST API with a
// bearer token (a read-only service account). env.Target: "namespace",
// "deployment", optionally "container" (default: the first) and
// "revision_annotation" (default "goflow.dev/revision", read for the SHA;
// the image tag is used when it is a SHA).
type Kubernetes struct {
	APIServer string // https://kubernetes.example:6443
	Token     TokenSource
	// CAData is the cluster CA in PEM; nil uses the system roots.
	CAData []byte
	// ConsoleURL, when set, is formatted with namespace and deployment for a
	// console link, e.g. "https://console.example/ns/%s/deployments/%s".
	ConsoleURL string
	HTTP       *http.Client
	Now        func() time.Time
}

func (k *Kubernetes) Kind() Kind { return KindKubernetes }

func (k *Kubernetes) client() (*http.Client, error) {
	hc := k.HTTP
	if hc == nil && k.CAData != nil {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(k.CAData) {
			return nil, fmt.Errorf("%w: bad cluster CA", ErrNotConfigured)
		}
		hc = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	}
	return readOnlyClient(hc), nil
}

type k8sDeployment struct {
	Metadata struct {
		Generation  int64             `json:"generation"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Replicas *int `json:"replicas"`
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Name  string `json:"name"`
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		Replicas           int   `json:"replicas"`
		UpdatedReplicas    int   `json:"updatedReplicas"`
		ReadyReplicas      int   `json:"readyReplicas"`
		AvailableReplicas  int   `json:"availableReplicas"`
		Conditions         []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

func (k *Kubernetes) read(ctx context.Context, env Environment) (*k8sDeployment, error) {
	ns, name := env.Target["namespace"], env.Target["deployment"]
	if k.APIServer == "" || ns == "" || name == "" {
		return nil, fmt.Errorf("%w: kubernetes needs api server, target.namespace and target.deployment", ErrNotConfigured)
	}
	hc, err := k.client()
	if err != nil {
		return nil, err
	}
	tok := ""
	if k.Token != nil {
		if tok, err = k.Token(ctx); err != nil {
			return nil, fmt.Errorf("%w: token: %v", ErrForbidden, err)
		}
	}
	u := strings.TrimRight(k.APIServer, "/") + "/apis/apps/v1/namespaces/" + url.PathEscape(ns) + "/deployments/" + url.PathEscape(name)
	var d k8sDeployment
	if err := getJSON(ctx, hc, u, tok, "deployment "+ns+"/"+name, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Status reads the Deployment: success when every desired replica is
// updated and available at the current generation, in_progress during a
// rollout, failure when the rollout passed its progress deadline, stopped at
// zero replicas.
func (k *Kubernetes) Status(ctx context.Context, env Environment) (Status, error) {
	now := nowFn(k.Now)()
	d, err := k.read(ctx, env)
	if err != nil {
		return Status{State: StateUnknown, ObservedAt: now}, err
	}
	desired := 1
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}
	st := Status{ObservedAt: now, Replicas: desired, ReadyReplicas: d.Status.ReadyReplicas}
	containers := d.Spec.Template.Spec.Containers
	want := env.Target["container"]
	for i, c := range containers {
		if (want == "" && i == 0) || c.Name == want {
			st.Image = c.Image
			st.ImageTag, st.ImageDigest = splitImage(c.Image)
		}
	}
	ann := env.Target["revision_annotation"]
	if ann == "" {
		ann = "goflow.dev/revision"
	}
	for _, m := range []map[string]string{d.Spec.Template.Metadata.Annotations, d.Metadata.Annotations} {
		if v := strings.ToLower(m[ann]); ValidSHA(v) && st.SHA == "" {
			st.SHA = v
		}
	}
	if st.SHA == "" && ValidSHA(st.ImageTag) {
		st.SHA = st.ImageTag
	}
	failed := ""
	for _, c := range d.Status.Conditions {
		if c.Type == "Progressing" && c.Status == "False" && c.Reason == "ProgressDeadlineExceeded" {
			failed = c.Message
		}
	}
	current := d.Status.ObservedGeneration >= d.Metadata.Generation
	switch {
	case desired == 0:
		st.State, st.Detail = StateStopped, "scaled to zero"
	case failed != "":
		st.State, st.Detail = StateFailure, "rollout failed: "+failed
	case current && d.Status.UpdatedReplicas >= desired && d.Status.AvailableReplicas >= desired && d.Status.Replicas == d.Status.UpdatedReplicas:
		st.State = StateSuccess
		st.Detail = fmt.Sprintf("%d/%d available", d.Status.AvailableReplicas, desired)
	default:
		st.State = StateInProgress
		st.Detail = fmt.Sprintf("rollout: %d/%d updated, %d available", d.Status.UpdatedReplicas, desired, d.Status.AvailableReplicas)
	}
	return st, nil
}

// Health is the health URL when set, else the Deployment's availability.
func (k *Kubernetes) Health(ctx context.Context, env Environment) (Health, error) {
	if env.HealthURL != "" {
		return CheckHealth(ctx, k.HTTP, env.HealthURL, nowFn(k.Now))
	}
	st, err := k.Status(ctx, env)
	h := Health{State: Unknown, ObservedAt: st.ObservedAt, Detail: st.Detail}
	if err != nil {
		return h, err
	}
	if st.ReadyReplicas > 0 {
		h.State = Healthy
	} else {
		h.State = Unhealthy
	}
	return h, nil
}

func (k *Kubernetes) ServedRevision(ctx context.Context, env Environment) (ServedRevision, error) {
	return ReadServedRevision(ctx, k.HTTP, env.VersionURL, nowFn(k.Now)())
}

func (k *Kubernetes) Links(env Environment) []Link {
	l := baseLinks(env)
	if k.ConsoleURL != "" {
		l = append(l, Link{Label: "Kubernetes", URL: fmt.Sprintf(k.ConsoleURL, env.Target["namespace"], env.Target["deployment"])})
	}
	return l
}

/* ───────────────────────── Fly.io ───────────────────────── */

// Fly reads an app's Machines through the Machines API with a read-only
// token (fly tokens create readonly). env.Target: "app", optionally
// "process_group".
type Fly struct {
	APIURL string // default https://api.machines.dev
	Token  TokenSource
	HTTP   *http.Client
	Now    func() time.Time
}

func (f *Fly) Kind() Kind { return KindFly }

type flyMachine struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Region   string `json:"region"`
	ImageRef struct {
		Registry   string `json:"registry"`
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
		Digest     string `json:"digest"`
		Labels     map[string]string
	} `json:"image_ref"`
	Config struct {
		Metadata map[string]string `json:"metadata"`
	} `json:"config"`
	Checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"checks"`
}

func (f *Fly) machines(ctx context.Context, env Environment) ([]flyMachine, error) {
	app := env.Target["app"]
	if app == "" || f.Token == nil {
		return nil, fmt.Errorf("%w: fly needs target.app and a read-only token", ErrNotConfigured)
	}
	tok, err := f.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: token: %v", ErrForbidden, err)
	}
	base := f.APIURL
	if base == "" {
		base = "https://api.machines.dev"
	}
	var ms []flyMachine
	if err := getJSON(ctx, readOnlyClient(f.HTTP), strings.TrimRight(base, "/")+"/v1/apps/"+url.PathEscape(app)+"/machines",
		tok, "fly app "+app, &ms); err != nil {
		return nil, err
	}
	if g := env.Target["process_group"]; g != "" {
		kept := ms[:0]
		for _, m := range ms {
			if m.Config.Metadata["fly_process_group"] == g {
				kept = append(kept, m)
			}
		}
		ms = kept
	}
	return ms, nil
}

// Status summarises the Machines: success when every Machine is started,
// in_progress while some are created, starting or replacing, failure when
// one failed, stopped when none run.
func (f *Fly) Status(ctx context.Context, env Environment) (Status, error) {
	now := nowFn(f.Now)()
	ms, err := f.machines(ctx, env)
	if err != nil {
		return Status{State: StateUnknown, ObservedAt: now}, err
	}
	st := Status{ObservedAt: now, Replicas: len(ms)}
	counts := map[string]int{}
	releases := map[string]bool{}
	for _, m := range ms {
		counts[m.State]++
		if m.State == "started" {
			st.ReadyReplicas++
			if st.ImageTag == "" {
				st.Image = m.ImageRef.Registry + "/" + m.ImageRef.Repository + ":" + m.ImageRef.Tag
				st.ImageTag, st.ImageDigest = m.ImageRef.Tag, m.ImageRef.Digest
			}
		}
		if v := m.Config.Metadata["fly_release_version"]; v != "" {
			releases[v] = true
		}
	}
	if ValidSHA(st.ImageTag) {
		st.SHA = st.ImageTag
	}
	var rel []string
	for r := range releases {
		rel = append(rel, "v"+r)
	}
	switch {
	case len(ms) == 0 || counts["started"] == 0 && counts["failed"] == 0 && counts["created"]+counts["starting"]+counts["replacing"] == 0:
		st.State = StateStopped
	case counts["failed"] > 0:
		st.State = StateFailure
	case counts["started"] == len(ms) && len(releases) <= 1:
		st.State = StateSuccess
	default:
		st.State = StateInProgress
	}
	st.Detail = fmt.Sprintf("%d/%d machines started", counts["started"], len(ms))
	if len(rel) > 0 {
		st.Detail += ", release " + strings.Join(rel, ",")
	}
	return st, nil
}

// Health is the health URL when set, else the Machines' checks.
func (f *Fly) Health(ctx context.Context, env Environment) (Health, error) {
	if env.HealthURL != "" {
		return CheckHealth(ctx, f.HTTP, env.HealthURL, nowFn(f.Now))
	}
	now := nowFn(f.Now)()
	ms, err := f.machines(ctx, env)
	if err != nil {
		return Health{State: Unknown, ObservedAt: now}, err
	}
	h := Health{State: Healthy, ObservedAt: now}
	started := 0
	for _, m := range ms {
		if m.State == "started" {
			started++
		}
		for _, c := range m.Checks {
			if c.Status != "passing" {
				h.State, h.Detail = Unhealthy, "check "+c.Name+" on "+m.ID+": "+c.Status
			}
		}
	}
	if started == 0 {
		h.State, h.Detail = Unhealthy, "no machine started"
	}
	return h, nil
}

func (f *Fly) ServedRevision(ctx context.Context, env Environment) (ServedRevision, error) {
	return ReadServedRevision(ctx, f.HTTP, env.VersionURL, nowFn(f.Now)())
}

func (f *Fly) Links(env Environment) []Link {
	l := baseLinks(env)
	if app := env.Target["app"]; app != "" {
		l = append(l, Link{Label: "Fly.io", URL: "https://fly.io/apps/" + url.PathEscape(app)})
	}
	return l
}

/* ───────────────────────── Railway ───────────────────────── */

// Railway reads the newest deployment of a service in an environment through
// Railway's public GraphQL API; it sends one fixed query and no mutation. env.Target: "project_id", "environment_id",
// "service_id". Without a Token (there is no Railway credential by default)
// Status falls back to the version endpoint.
type Railway struct {
	APIURL string // default https://backboard.railway.com/graphql/v2
	Token  TokenSource
	HTTP   *http.Client
	Now    func() time.Time
}

func (r *Railway) Kind() Kind { return KindRailway }

const railwayQuery = `query($input: DeploymentListInput!) {
  deployments(first: 1, input: $input) { edges { node { id status createdAt staticUrl url meta } } }
}`

// Status maps Railway's deployment status: SUCCESS success; BUILDING,
// DEPLOYING, INITIALIZING, QUEUED, WAITING in_progress; FAILED, CRASHED
// failure; REMOVED, REMOVING inactive; SLEEPING stopped.
func (r *Railway) Status(ctx context.Context, env Environment) (Status, error) {
	now := nowFn(r.Now)()
	if r.Token == nil {
		st, err := (&HTTPTarget{HTTP: r.HTTP, Now: r.Now}).Status(ctx, env)
		st.Detail = "no Railway token: from the version endpoint"
		return st, err
	}
	in := map[string]string{"projectId": env.Target["project_id"], "environmentId": env.Target["environment_id"], "serviceId": env.Target["service_id"]}
	if in["projectId"] == "" || in["environmentId"] == "" || in["serviceId"] == "" {
		return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: railway needs target.project_id, environment_id, service_id", ErrNotConfigured)
	}
	tok, err := r.Token(ctx)
	if err != nil {
		return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: token: %v", ErrForbidden, err)
	}
	body, _ := json.Marshal(map[string]any{"query": railwayQuery, "variables": map[string]any{"input": in}})
	base := r.APIURL
	if base == "" {
		base = "https://backboard.railway.com/graphql/v2"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(body))
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := defaultClient(r.HTTP).Do(req)
	if err != nil {
		return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return Status{State: StateUnknown, ObservedAt: now}, classify(resp.StatusCode, "railway")
	}
	var out struct {
		Data struct {
			Deployments struct {
				Edges []struct {
					Node struct {
						ID        string         `json:"id"`
						Status    string         `json:"status"`
						StaticURL string         `json:"staticUrl"`
						Meta      map[string]any `json:"meta"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"deployments"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if len(out.Errors) > 0 {
		msg := out.Errors[0].Message
		if strings.Contains(strings.ToLower(msg), "not authorized") {
			return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: %s", ErrForbidden, msg)
		}
		return Status{State: StateUnknown, ObservedAt: now}, fmt.Errorf("%w: %s", ErrUnreachable, msg)
	}
	st := Status{State: StateUnknown, ObservedAt: now}
	if len(out.Data.Deployments.Edges) == 0 {
		st.Detail = "no deployment"
		return st, nil
	}
	n := out.Data.Deployments.Edges[0].Node
	switch strings.ToUpper(n.Status) {
	case "SUCCESS":
		st.State = StateSuccess
	case "BUILDING", "DEPLOYING", "INITIALIZING", "QUEUED", "WAITING":
		st.State = StateInProgress
	case "FAILED", "CRASHED":
		st.State = StateFailure
	case "REMOVED", "REMOVING":
		st.State = StateInactive
	case "SLEEPING":
		st.State = StateStopped
	}
	if sha, ok := n.Meta["commitHash"].(string); ok && ValidSHA(strings.ToLower(sha)) {
		st.SHA = strings.ToLower(sha)
	}
	if img, ok := n.Meta["image"].(string); ok {
		st.Image = img
		st.ImageTag, st.ImageDigest = splitImage(img)
	}
	st.Detail = "deployment " + n.ID + " " + strings.ToLower(n.Status)
	return st, nil
}

func (r *Railway) Health(ctx context.Context, env Environment) (Health, error) {
	return CheckHealth(ctx, r.HTTP, env.HealthURL, nowFn(r.Now))
}

func (r *Railway) ServedRevision(ctx context.Context, env Environment) (ServedRevision, error) {
	return ReadServedRevision(ctx, r.HTTP, env.VersionURL, nowFn(r.Now)())
}

func (r *Railway) Links(env Environment) []Link {
	l := baseLinks(env)
	if p, e := env.Target["project_id"], env.Target["environment_id"]; p != "" {
		u := "https://railway.com/project/" + url.PathEscape(p)
		if e != "" {
			u += "?environmentId=" + url.QueryEscape(e)
		}
		l = append(l, Link{Label: "Railway", URL: u})
	}
	return l
}

// Compile-time checks.
var (
	_ DeployTarget = (*HTTPTarget)(nil)
	_ DeployTarget = (*Kubernetes)(nil)
	_ DeployTarget = (*Fly)(nil)
	_ DeployTarget = (*Railway)(nil)
)
