package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

func token(s string) TokenSource { return func(context.Context) (string, error) { return s, nil } }

func TestServedRevisionAndVerify(t *testing.T) {
	answers := map[string]string{
		"/json":    `{"sha":"` + sha + `","migration":"20261201_add_index"}`,
		"/nested":  `{"build":{"commit":"` + strings.ToUpper(sha[:12]) + `"},"schema_version":42}`,
		"/text":    sha + "\n",
		"/garbage": `{"version":"v1.2.3"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a, ok := answers[r.URL.Path]; ok {
			w.Write([]byte(a))
			return
		}
		w.WriteHeader(503)
	}))
	defer srv.Close()
	ctx, now := context.Background(), time.Now()

	sr, err := ReadServedRevision(ctx, nil, srv.URL+"/json", now)
	if err != nil || sr.SHA != sha || sr.Migration != "20261201_add_index" {
		t.Fatalf("%+v %v", sr, err)
	}
	if sr, _ := ReadServedRevision(ctx, nil, srv.URL+"/nested", now); sr.SHA != sha[:12] || sr.Migration != "42" {
		t.Fatalf("nested %+v", sr)
	}
	if sr, _ := ReadServedRevision(ctx, nil, srv.URL+"/text", now); sr.SHA != sha {
		t.Fatalf("text %+v", sr)
	}
	// A version endpoint that answers something other than a SHA is unknown.
	sr, err = ReadServedRevision(ctx, nil, srv.URL+"/garbage", now)
	if err != nil || sr.SHA != "" {
		t.Fatalf("garbage %+v %v", sr, err)
	}
	if v, _ := Verify(sr, sha, nil); v != VerifyUnknown {
		t.Fatalf("unknown read as %s", v)
	}
	if _, err := ReadServedRevision(ctx, nil, srv.URL+"/down", now); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("down: %v", err)
	}
	if _, err := ReadServedRevision(ctx, nil, "", now); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unset: %v", err)
	}

	served := ServedRevision{SHA: sha}
	if v, _ := Verify(served, sha[:10], nil); v != VerifyVerified {
		t.Fatal("prefix match")
	}
	other := "fedcba9876543210fedcba9876543210fedcba98"
	if v, _ := Verify(served, other, nil); v != VerifyUnverified {
		t.Fatal("different sha without ancestry")
	}
	desc := func(a, d string) (bool, error) { return a == other && d == sha, nil }
	if v, _ := Verify(served, other, desc); v != VerifyVerified {
		t.Fatal("descendant not verified")
	}
}

func TestHTTPTargetAndHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			json.NewEncoder(w).Encode(map[string]string{"sha": sha})
		case "/healthz":
			w.WriteHeader(200)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	env := Environment{Name: "dev", URL: srv.URL, VersionURL: srv.URL + "/version", HealthURL: srv.URL + "/healthz"}
	tgt := &HTTPTarget{}
	st, err := tgt.Status(context.Background(), env)
	if err != nil || st.State != StateSuccess || st.SHA != sha {
		t.Fatalf("%+v %v", st, err)
	}
	h, _ := tgt.Health(context.Background(), env)
	if h.State != Healthy || h.HTTPStatus != 200 {
		t.Fatalf("%+v", h)
	}
	env.HealthURL = srv.URL + "/broken"
	if h, _ := tgt.Health(context.Background(), env); h.State != Unhealthy {
		t.Fatalf("%+v", h)
	}
	env.HealthURL = "http://127.0.0.1:1/nothing"
	if h, _ := tgt.Health(context.Background(), env); h.State != Unknown {
		t.Fatalf("%+v", h)
	}
	if l := tgt.Links(env); len(l) != 1 || l[0].URL != srv.URL {
		t.Fatalf("%+v", l)
	}
}

func k8sServer(t *testing.T, dep map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sa-token" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path != "/apis/apps/v1/namespaces/shop/deployments/web" {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(dep)
	}))
}

func deployment(gen, observed int64, replicas, updated, available int, image string, conds ...map[string]any) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"generation": gen, "annotations": map[string]any{}},
		"spec": map[string]any{"replicas": replicas, "template": map[string]any{
			"metadata": map[string]any{"annotations": map[string]any{"goflow.dev/revision": sha}},
			"spec":     map[string]any{"containers": []any{map[string]any{"name": "web", "image": image}}},
		}},
		"status": map[string]any{"observedGeneration": observed, "replicas": updated, "updatedReplicas": updated,
			"readyReplicas": available, "availableReplicas": available, "conditions": conds},
	}
}

func TestKubernetes(t *testing.T) {
	env := Environment{Name: "prod", Target: map[string]string{"namespace": "shop", "deployment": "web"}}
	cases := []struct {
		name string
		dep  map[string]any
		want State
	}{
		{"rolled out", deployment(3, 3, 2, 2, 2, "ghcr.io/acme/web:v1.4.0@sha256:abc"), StateSuccess},
		{"rolling", deployment(4, 3, 2, 1, 2, "ghcr.io/acme/web:v1.5.0"), StateInProgress},
		{"failed", deployment(4, 4, 2, 1, 1, "ghcr.io/acme/web:v1.5.0",
			map[string]any{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded", "message": "too slow"}), StateFailure},
		{"zero", deployment(2, 2, 0, 0, 0, "ghcr.io/acme/web:v1"), StateStopped},
	}
	for _, c := range cases {
		srv := k8sServer(t, c.dep)
		k := &Kubernetes{APIServer: srv.URL, Token: token("sa-token")}
		st, err := k.Status(context.Background(), env)
		srv.Close()
		if err != nil || st.State != c.want {
			t.Errorf("%s: %+v %v", c.name, st, err)
		}
		if c.name == "rolled out" && (st.ImageTag != "v1.4.0" || st.ImageDigest != "sha256:abc" || st.SHA != sha || st.ReadyReplicas != 2) {
			t.Errorf("image %+v", st)
		}
	}
	srv := k8sServer(t, deployment(1, 1, 1, 1, 1, "x:y"))
	defer srv.Close()
	bad := &Kubernetes{APIServer: srv.URL, Token: token("wrong")}
	if _, err := bad.Status(context.Background(), env); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forbidden: %v", err)
	}
	k := &Kubernetes{APIServer: srv.URL, Token: token("sa-token"), ConsoleURL: "https://console/ns/%s/deploy/%s"}
	if _, err := k.Status(context.Background(), Environment{Target: map[string]string{"namespace": "shop", "deployment": "nope"}}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing deployment: %v", err)
	}
	if h, err := k.Health(context.Background(), env); err != nil || h.State != Healthy {
		t.Fatalf("%+v %v", h, err)
	}
	if l := k.Links(env); l[len(l)-1].URL != "https://console/ns/shop/deploy/web" {
		t.Fatalf("%+v", l)
	}
}

func TestReadOnlyTransport(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	hc := readOnlyClient(nil)
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		req, _ := http.NewRequest(m, srv.URL, nil)
		if _, err := hc.Do(req); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s: %v", m, err)
		}
	}
	if hit {
		t.Fatal("a write reached the server")
	}
}

func TestFly(t *testing.T) {
	machines := []map[string]any{
		{"id": "m1", "state": "started", "image_ref": map[string]any{"registry": "registry.fly.io", "repository": "shop", "tag": sha, "digest": "sha256:d1"},
			"config": map[string]any{"metadata": map[string]any{"fly_release_version": "12", "fly_process_group": "app"}},
			"checks": []any{map[string]any{"name": "http", "status": "passing"}}},
		{"id": "m2", "state": "started", "image_ref": map[string]any{"tag": sha},
			"config": map[string]any{"metadata": map[string]any{"fly_release_version": "12", "fly_process_group": "app"}}},
		{"id": "w1", "state": "stopped", "config": map[string]any{"metadata": map[string]any{"fly_process_group": "worker"}}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fly-ro" || r.URL.Path != "/v1/apps/shop/machines" {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(machines)
	}))
	defer srv.Close()
	f := &Fly{APIURL: srv.URL, Token: token("fly-ro")}
	env := Environment{Name: "prod", Target: map[string]string{"app": "shop", "process_group": "app"}}
	st, err := f.Status(context.Background(), env)
	if err != nil || st.State != StateSuccess || st.SHA != sha || st.ReadyReplicas != 2 || !strings.Contains(st.Detail, "release v12") {
		t.Fatalf("%+v %v", st, err)
	}
	machines[1]["state"] = "replacing"
	if st, _ := f.Status(context.Background(), env); st.State != StateInProgress {
		t.Fatalf("replacing %+v", st)
	}
	machines[1]["state"] = "failed"
	if st, _ := f.Status(context.Background(), env); st.State != StateFailure {
		t.Fatalf("failed %+v", st)
	}
	if st, _ := f.Status(context.Background(), Environment{Target: map[string]string{"app": "shop", "process_group": "worker"}}); st.State != StateStopped {
		t.Fatalf("worker %+v", st)
	}
	machines[1]["state"] = "started"
	machines[1]["checks"] = []any{map[string]any{"name": "http", "status": "critical"}}
	if h, _ := f.Health(context.Background(), env); h.State != Unhealthy {
		t.Fatalf("health %+v", h)
	}
	if _, err := (&Fly{APIURL: srv.URL, Token: token("nope")}).Status(context.Background(), env); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forbidden %v", err)
	}
	if l := f.Links(env); l[len(l)-1].URL != "https://fly.io/apps/shop" {
		t.Fatal(l)
	}
}

func TestRailway(t *testing.T) {
	status := "SUCCESS"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Query     string                       `json:"query"`
			Variables map[string]map[string]string `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		if r.Header.Get("Authorization") != "Bearer rw" {
			json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "Not Authorized"}}})
			return
		}
		if strings.Contains(b.Query, "mutation") || b.Variables["input"]["serviceId"] != "svc" {
			t.Errorf("bad query %+v", b)
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"deployments": map[string]any{"edges": []any{
			map[string]any{"node": map[string]any{"id": "dep1", "status": status, "meta": map[string]any{"commitHash": strings.ToUpper(sha)}}},
		}}}})
	}))
	defer srv.Close()
	env := Environment{Name: "uat", Target: map[string]string{"project_id": "p", "environment_id": "e", "service_id": "svc"}}
	r := &Railway{APIURL: srv.URL, Token: token("rw")}
	for s, want := range map[string]State{"SUCCESS": StateSuccess, "DEPLOYING": StateInProgress, "CRASHED": StateFailure, "REMOVED": StateInactive, "SLEEPING": StateStopped} {
		status = s
		st, err := r.Status(context.Background(), env)
		if err != nil || st.State != want || st.SHA != sha {
			t.Errorf("%s: %+v %v", s, st, err)
		}
	}
	if _, err := (&Railway{APIURL: srv.URL, Token: token("x")}).Status(context.Background(), env); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forbidden: %v", err)
	}
	if _, err := r.Status(context.Background(), Environment{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured: %v", err)
	}
	// Without a token: the version endpoint.
	ver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sha)) }))
	defer ver.Close()
	env.VersionURL = ver.URL
	st, err := (&Railway{}).Status(context.Background(), env)
	if err != nil || st.State != StateSuccess || st.SHA != sha {
		t.Fatalf("tokenless %+v %v", st, err)
	}
	if l := r.Links(env); l[len(l)-1].URL != "https://railway.com/project/p?environmentId=e" {
		t.Fatal(l)
	}
}

func TestSplitImage(t *testing.T) {
	for in, want := range map[string][2]string{
		"ghcr.io/a/b:v1@sha256:x": {"v1", "sha256:x"},
		"localhost:5000/a/b":      {"", ""},
		"localhost:5000/a/b:tag":  {"tag", ""},
		"b@sha256:y":              {"", "sha256:y"},
	} {
		tag, dig := splitImage(in)
		if tag != want[0] || dig != want[1] {
			t.Errorf("%s: %q %q", in, tag, dig)
		}
	}
}
