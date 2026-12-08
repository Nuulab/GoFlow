package sandbox

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const testDigest = "sha256:4f1c2a9d7b3e6f805a1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6"

// A complete example Spec in its JSON form.
const exampleSpec = `{
  "schema_version": "1",
  "provider": "docker",
  "key": "H-dev2-00017",
  "sandbox": "gf-h-dev2-00017-8f4a",
  "image": "registry.goflow.internal/goflow/sandbox-rust-node@sha256:4f1c2a9d7b3e6f805a1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6",
  "user": "10001:10001",
  "capDrop": ["ALL"],
  "securityOpt": ["no-new-privileges"],
  "seccompProfile": "agent",
  "pidsLimit": 1024,
  "size": {"cpu": 2, "memoryMb": 6144},
  "networkMode": "gfnet-gf-h-dev2-00017-8f4a",
  "mounts": [
    {"type": "bind", "source": "/srv/goflow/work/gf-h-dev2-00017-8f4a", "target": "/work"},
    {"type": "bind", "source": "/srv/goflow/out/gf-h-dev2-00017-8f4a", "target": "/out"},
    {"type": "bind", "source": "/srv/goflow/release/v2.0.0/factory", "target": "/opt/factory", "readOnly": true},
    {"type": "bind", "source": "/run/goflow/sandboxes/gf-h-dev2-00017-8f4a/ctx", "target": "/run/factory", "readOnly": true},
    {"type": "bind", "source": "/run/goflow/sandboxes/gf-h-dev2-00017-8f4a/handoff.json", "target": "/run/factory/handoff.json"},
    {"type": "bind", "source": "/run/goflow/sandboxes/gf-h-dev2-00017-8f4a/events.sock", "target": "/run/factory/events.sock"},
    {"type": "tmpfs", "target": "/tmp"},
    {"type": "tmpfs", "target": "/home/agent"}
  ],
  "labels": {
    "goflow.hire": "H-dev2-00017",
    "goflow.job": "019a7c2e-8f4a-7b1e-9c3d-5a6b7c8d9e0f",
    "goflow.team": "dev2",
    "goflow.role": "dev",
    "goflow.sandbox": "gf-h-dev2-00017-8f4a"
  },
  "env": {
    "ANTHROPIC_BASE_URL": "http://gateway.factory.internal",
    "HTTPS_PROXY": "http://egress.factory.internal:3128",
    "GOFLOW_HIRE_KEY": "H-dev2-00017",
    "GIT_AUTHOR_NAME": "dev agent (dev2)",
    "NPM_CONFIG_CACHE": "/home/agent/.npm"
  },
  "timeoutMs": 5700000
}`

func TestDecodeExampleSpec(t *testing.T) {
	s, err := DecodeSpec([]byte(exampleSpec))
	if err != nil {
		t.Fatal(err)
	}
	if cpu, mem := s.Size.Limits(); cpu != 2 || mem != 6144 {
		t.Fatalf("size = %v %v", cpu, mem)
	}
	if !s.ReadOnlyRoot() || s.UID() != 10001 || s.GID() != 10001 {
		t.Fatalf("defaults: ro=%v uid=%d gid=%d", s.ReadOnlyRoot(), s.UID(), s.GID())
	}
	// Round trip keeps the schema's field names.
	b, _ := json.Marshal(s)
	for _, name := range []string{`"schema_version"`, `"capDrop"`, `"securityOpt"`, `"seccompProfile"`, `"pidsLimit"`,
		`"networkMode"`, `"timeoutMs"`, `"readOnly":true`, `"size":{"cpu":2,"memoryMb":6144}`} {
		if !strings.Contains(string(b), name) {
			t.Errorf("marshalled spec lacks %s", name)
		}
	}
	s2, err := DecodeSpec(b)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if s2.Sandbox != s.Sandbox || len(s2.Mounts) != len(s.Mounts) {
		t.Fatal("round trip changed it")
	}
}

func TestDecodeGateSpecPresetSize(t *testing.T) {
	s := NewSpec("G-qa-5a6b7c8d", "gf-g-qa-5a6b7c8d-1c2e", "alpine@"+testDigest, "job-1")
	s.Size = Size{Preset: "large"}
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"size":"large"`) || !strings.Contains(string(b), `"network":"none"`) {
		t.Fatalf("marshal: %s", b)
	}
	got, err := DecodeSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	if cpu, mem := got.Size.Limits(); cpu != 4 || mem != 8192 {
		t.Fatalf("large = %v %v", cpu, mem)
	}
}

func TestDecodeRefusesUnknownFields(t *testing.T) {
	for name, patch := range map[string]string{
		"capAdd":     `"capAdd": ["SYS_ADMIN"],`,
		"privileged": `"privileged": true,`,
		"secrets":    `"secrets": {"X": "y"},`,
		"volumes":    `"volumes": ["/:/host"],`,
		"pidMode":    `"pidMode": "host",`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(exampleSpec, `"user":`, patch+` "user":`, 1)
			_, err := DecodeSpec([]byte(doc))
			if !errors.Is(err, ErrRefused) {
				t.Fatalf("err = %v, want refused", err)
			}
		})
	}
	if _, err := DecodeSpec([]byte(strings.Replace(exampleSpec, `"memoryMb": 6144`, `"memoryMb": 6144, "gpu": 1`, 1))); !errors.Is(err, ErrRefused) {
		t.Fatalf("unknown size field: %v", err)
	}
	if _, err := DecodeSpec([]byte(exampleSpec + `{}`)); !errors.Is(err, ErrRefused) {
		t.Fatalf("trailing data: %v", err)
	}
}

func validSpec() Spec {
	s := NewSpec("H-dev2-00017", "gf-h-dev2-00017-8f4a", "registry.example.com/goflow/sandbox-go@"+testDigest, "job-1")
	s.Mounts = append(s.Mounts, Mount{Type: "bind", Source: "/srv/goflow/work/gf-h-dev2-00017-8f4a", Target: "/work"})
	return s
}

func TestValidateRejects(t *testing.T) {
	if err := validSpec().Validate(); err != nil {
		t.Fatalf("valid spec: %v", err)
	}
	cases := map[string]struct {
		mut  func(*Spec)
		want string
	}{
		"schema version":   {func(s *Spec) { s.SchemaVersion = "2" }, "schema_version"},
		"provider":         {func(s *Spec) { s.Provider = "fly" }, "provider"},
		"key":              {func(s *Spec) { s.Key = "../x" }, "key"},
		"sandbox upper":    {func(s *Spec) { s.Sandbox = "Gf-H" }, "sandbox"},
		"image":            {func(s *Spec) { s.Image = "UPPER/case" }, "image"},
		"bad digest":       {func(s *Spec) { s.Image = "alpine@sha256:abc" }, "image"},
		"root user":        {func(s *Spec) { s.User = "0:0" }, "root"},
		"root group":       {func(s *Spec) { s.User = "10001:0" }, "root"},
		"named user":       {func(s *Spec) { s.User = "agent" }, "user"},
		"capDrop":          {func(s *Spec) { s.CapDrop = []string{"NET_RAW"} }, "capDrop"},
		"capDrop extra":    {func(s *Spec) { s.CapDrop = []string{"ALL", "ALL"} }, "capDrop"},
		"no nnp":           {func(s *Spec) { s.SecurityOpt = nil }, "no-new-privileges"},
		"seccomp unconf":   {func(s *Spec) { s.SecurityOpt = append(s.SecurityOpt, "seccomp=unconfined") }, "securityOpt"},
		"apparmor unconf":  {func(s *Spec) { s.SecurityOpt = append(s.SecurityOpt, "apparmor=unconfined") }, "securityOpt"},
		"dup opt":          {func(s *Spec) { s.SecurityOpt = append(s.SecurityOpt, "no-new-privileges") }, "duplicate"},
		"profile":          {func(s *Spec) { s.SeccompProfile = "unconfined" }, "seccompProfile"},
		"pids low":         {func(s *Spec) { s.PidsLimit = 1 }, "pidsLimit"},
		"pids high":        {func(s *Spec) { s.PidsLimit = 100000 }, "pidsLimit"},
		"preset":           {func(s *Spec) { s.Size = Size{Preset: "huge"} }, "size"},
		"cpu":              {func(s *Spec) { s.Size = Size{CPU: 0, MemoryMb: 1024} }, "size.cpu"},
		"memory":           {func(s *Spec) { s.Size = Size{CPU: 1, MemoryMb: 64} }, "size.memoryMb"},
		"runtime":          {func(s *Spec) { s.Runtime = "runc" }, "runtime"},
		"both networks":    {func(s *Spec) { s.NetworkMode = "goflow-net-x" }, "exactly one"},
		"no network":       {func(s *Spec) { s.Network = "" }, "one is required"},
		"network host":     {func(s *Spec) { s.Network = "host" }, "network"},
		"networkMode host": {func(s *Spec) { s.Network, s.NetworkMode = "", "host" }, "networkMode"},
		"networkMode cont": {func(s *Spec) { s.Network, s.NetworkMode = "", "container:abc" }, "networkMode"},
		"volume mount":     {func(s *Spec) { s.Mounts = append(s.Mounts, Mount{Type: "volume", Source: "v", Target: "/data"}) }, "volume"},
		"bind target":      {func(s *Spec) { s.Mounts[2].Target = "/" }, "bind target"},
		"bind etc target":  {func(s *Spec) { s.Mounts[2].Target = "/etc" }, "bind target"},
		"relative source":  {func(s *Spec) { s.Mounts[2].Source = "srv/work" }, "absolute"},
		"dotdot source":    {func(s *Spec) { s.Mounts[2].Source = "/srv/goflow/work/../../etc" }, ".."},
		"unclean source":   {func(s *Spec) { s.Mounts[2].Source = "/srv//goflow/work" }, "clean"},
		"ro target":        {func(s *Spec) { s.Mounts[2].Target = "/opt/factory" }, "readOnly"},
		"tmpfs target":     {func(s *Spec) { s.Mounts[0].Target = "/var" }, "tmpfs target"},
		"tmpfs source":     {func(s *Spec) { s.Mounts[0].Source = "/x" }, "no source"},
		"dup target":       {func(s *Spec) { s.Mounts = append(s.Mounts, Mount{Type: "tmpfs", Target: "/tmp"}) }, "duplicate target"},
		"ro root no tmp":   {func(s *Spec) { s.Mounts = s.Mounts[1:] }, "tmpfs at /tmp"},
		"no mounts":        {func(s *Spec) { s.Mounts = nil }, "mounts"},
		"label key":        {func(s *Spec) { s.Labels["com.docker.x"] = "1" }, "not allowed"},
		"label sandbox":    {func(s *Spec) { s.Labels[LabelSandbox] = "other" }, "must equal"},
		"no job":           {func(s *Spec) { delete(s.Labels, LabelJob) }, "goflow.job"},
		"reserved label":   {func(s *Spec) { s.Labels[LabelManaged] = "true" }, "not allowed"},
		"env lower":        {func(s *Spec) { s.Env["path"] = "/x" }, "upper case"},
		"env token":        {func(s *Spec) { s.Env["ANTHROPIC_AUTH_TOKEN"] = "x" }, "credential"},
		"env api key":      {func(s *Spec) { s.Env["OPENAI_API_KEY"] = "x" }, "credential"},
		"env secret":       {func(s *Spec) { s.Env["MY_SECRET_VALUE"] = "x" }, "credential"},
		"env long":         {func(s *Spec) { s.Env["X"] = strings.Repeat("a", 2001) }, "longer"},
		"timeout low":      {func(s *Spec) { s.TimeoutMs = 1000 }, "timeoutMs"},
		"timeout high":     {func(s *Spec) { s.TimeoutMs = 1 << 40 }, "timeoutMs"},
		"ulimit name":      {func(s *Spec) { s.Ulimits = []Ulimit{{Name: "bogus", Soft: 1, Hard: 1}} }, "unknown"},
		"ulimit order":     {func(s *Spec) { s.Ulimits = []Ulimit{{Name: "nofile", Soft: 9, Hard: 1}} }, "soft"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSpec().Clone()
			c.mut(&s)
			err := s.Validate()
			var re *RefusedError
			if !errors.As(err, &re) {
				t.Fatalf("err = %v, want *RefusedError", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestValidateReportsEveryReason(t *testing.T) {
	s := validSpec()
	s.User, s.PidsLimit, s.Env["DB_PASSWORD"] = "0:0", 1, "x"
	var re *RefusedError
	if !errors.As(s.Validate(), &re) || len(re.Reasons) != 3 {
		t.Fatalf("want 3 reasons, got %v", re)
	}
}

func TestCloneIsDeep(t *testing.T) {
	s := validSpec()
	c := s.Clone()
	c.Labels[LabelJob] = "changed"
	c.Env["X"] = "y"
	c.Mounts[0].Target = "/x"
	if s.Labels[LabelJob] == "changed" || s.Env["X"] == "y" || s.Mounts[0].Target == "/x" {
		t.Fatal("Clone shares state")
	}
}

func TestParseImageRef(t *testing.T) {
	cases := []struct{ in, repo, tag, digest string }{
		{"alpine", "docker.io/library/alpine", "", ""},
		{"alpine:3.20", "docker.io/library/alpine", "3.20", ""},
		{"acme/tool:1", "docker.io/acme/tool", "1", ""},
		{"ghcr.io/acme/sb@" + testDigest, "ghcr.io/acme/sb", "", testDigest},
		{"localhost:5000/sb:dev@" + testDigest, "localhost:5000/sb", "dev", testDigest},
		{"registry.example.com/goflow/sandbox-go@" + testDigest, "registry.example.com/goflow/sandbox-go", "", testDigest},
	}
	for _, c := range cases {
		r, err := ParseImageRef(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if r.Repository != c.repo || r.Tag != c.tag || r.Digest != c.digest {
			t.Errorf("%s = %+v", c.in, r)
		}
	}
	for _, bad := range []string{"", "@" + testDigest, "a@sha256:xyz", "a:b:c/d", "Ab/c", "a/-b"} {
		if _, err := ParseImageRef(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}
