package sandbox

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker is a fake Docker Engine API served over a Unix socket. It keeps
// just enough state for the provider: containers (as their inspect JSON),
// images, networks, execs and a per-container file store and log.
type fakeDocker struct {
	t      *testing.T
	socket string
	srv    *httptest.Server

	mu         sync.Mutex
	calls      []string
	containers map[string]*fakeContainer // by id
	images     map[string]dkImageJSON    // by reference
	networks   map[string]*dkNetworkJSON // by name
	execs      map[string]*fakeExec
	nextID     int
	apiVersion string
	// tamper, when set, edits the inspect JSON before it is returned.
	tamper func(*dkContainerJSON)
	// kills records exec markers killed by the timeout path.
	kills []string
}

type fakeContainer struct {
	json  dkContainerJSON
	files map[string][]byte
	logs  bytes.Buffer
}

type fakeExec struct {
	container *fakeContainer
	cmd       []string
	env       []string
	user      string
	stdin     bool
	running   bool
	exitCode  int
}

func newFakeDocker(t *testing.T) *fakeDocker {
	t.Helper()
	dir, err := os.MkdirTemp("", "gfsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeDocker{
		t: t, socket: filepath.Join(dir, "docker.sock"),
		containers: map[string]*fakeContainer{}, images: map[string]dkImageJSON{},
		networks: map[string]*dkNetworkJSON{}, execs: map[string]*fakeExec{}, apiVersion: "1.45",
	}
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.Listener = ln
	f.srv.Start()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDocker) addImage(ref, digest string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img := dkImageJSON{ID: "sha256:img" + fmt.Sprint(len(f.images))}
	r, _ := ParseImageRef(ref)
	if digest != "" {
		img.RepoDigests = []string{r.Repository + "@" + digest}
	}
	f.images[ref] = img
}

func (f *fakeDocker) callLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeDocker) lookup(idOrName string) *fakeContainer {
	if c, ok := f.containers[idOrName]; ok {
		return c
	}
	for _, c := range f.containers {
		if c.json.Name == "/"+idOrName {
			return c
		}
	}
	return nil
}

func writeJ(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func dkErr(w http.ResponseWriter, status int, msg string) {
	writeJ(w, status, map[string]string{"message": msg})
}

func (f *fakeDocker) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()

	if r.URL.Path == "/version" {
		writeJ(w, 200, map[string]string{"ApiVersion": f.apiVersion, "MinAPIVersion": "1.24"})
		return
	}
	prefix := "/v" + f.apiVersion
	if !strings.HasPrefix(r.URL.Path, prefix+"/") {
		dkErr(w, 400, "unversioned or wrong version: "+r.URL.Path)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(strings.Trim(p, "/"), "/")

	f.mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			locked = false
			f.mu.Unlock()
		}
	}
	defer unlock()

	switch {
	case r.Method == "POST" && p == "/containers/create":
		var req dkCreateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			dkErr(w, 400, err.Error())
			return
		}
		name := r.URL.Query().Get("name")
		if f.lookup(name) != nil {
			dkErr(w, 409, "Conflict. The container name \"/"+name+"\" is already in use")
			return
		}
		img, ok := f.images[req.Image]
		if !ok {
			dkErr(w, 404, "No such image: "+req.Image)
			return
		}
		f.nextID++
		id := fmt.Sprintf("c%063d", f.nextID)
		c := &fakeContainer{files: map[string][]byte{}}
		c.json.ID, c.json.Name, c.json.Image = id, "/"+name, img.ID
		c.json.Created = time.Now().UTC().Format(time.RFC3339Nano)
		c.json.State.Status = "created"
		c.json.Config = req.dkContainerConfig
		c.json.Config.Env = append([]string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}, req.Env...)
		c.json.HostConfig = req.HostConfig
		if c.json.HostConfig.Runtime == "" {
			c.json.HostConfig.Runtime = "runc"
		}
		for _, m := range req.HostConfig.Mounts {
			c.json.Mounts = append(c.json.Mounts, dkMountPoint{Type: m.Type, Source: m.Source, Destination: m.Target, RW: !m.ReadOnly})
		}
		c.json.NetworkSettings.Networks = map[string]json.RawMessage{req.HostConfig.NetworkMode: json.RawMessage(`{}`)}
		f.containers[id] = c
		writeJ(w, 201, map[string]any{"Id": id, "Warnings": []string{}})

	case r.Method == "POST" && p == "/images/create":
		ref := r.URL.Query().Get("fromImage")
		rr, _ := ParseImageRef(ref)
		f.images[ref] = dkImageJSON{ID: "sha256:pulled", RepoDigests: []string{rr.Repository + "@" + rr.Digest}}
		w.WriteHeader(200)
		fmt.Fprintln(w, `{"status":"Pulling"}`)
		fmt.Fprintln(w, `{"status":"Downloaded"}`)

	case len(parts) == 3 && parts[0] == "images" && parts[2] == "json":
		for _, img := range f.images {
			if img.ID == parts[1] {
				writeJ(w, 200, img)
				return
			}
		}
		dkErr(w, 404, "no such image")

	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "start" && r.Method == "POST":
		c := f.lookup(parts[1])
		if c == nil {
			dkErr(w, 404, "No such container")
			return
		}
		c.json.State.Status, c.json.State.Running = "running", true
		w.WriteHeader(204)

	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "json":
		c := f.lookup(parts[1])
		if c == nil {
			dkErr(w, 404, "No such container: "+parts[1])
			return
		}
		out := c.json
		raw, _ := json.Marshal(out)
		var cp dkContainerJSON
		_ = json.Unmarshal(raw, &cp)
		if f.tamper != nil {
			f.tamper(&cp)
		}
		writeJ(w, 200, cp)

	case len(parts) == 2 && parts[0] == "containers" && r.Method == "DELETE":
		c := f.lookup(parts[1])
		if c == nil {
			dkErr(w, 404, "No such container")
			return
		}
		delete(f.containers, c.json.ID)
		w.WriteHeader(204)

	case p == "/containers/json" && r.Method == "GET":
		var filters map[string][]string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		var out []map[string]any
		for _, c := range f.containers {
			ok := true
			for _, l := range filters["label"] {
				k, v, _ := strings.Cut(l, "=")
				if c.json.Config.Labels[k] != v {
					ok = false
				}
			}
			if ok {
				out = append(out, map[string]any{"Id": c.json.ID, "Image": c.json.Config.Image, "Labels": c.json.Config.Labels,
					"State": c.json.State.Status, "Created": time.Now().Unix(),
					"HostConfig": map[string]string{"NetworkMode": c.json.HostConfig.NetworkMode}})
			}
		}
		writeJ(w, 200, out)

	case p == "/networks/create" && r.Method == "POST":
		var n dkNetworkJSON
		_ = json.NewDecoder(r.Body).Decode(&n)
		n.ID = "n-" + n.Name
		f.networks[n.Name] = &n
		writeJ(w, 201, map[string]string{"Id": n.ID})

	case len(parts) == 2 && parts[0] == "networks":
		n, ok := f.networks[parts[1]]
		if !ok {
			dkErr(w, 404, "network "+parts[1]+" not found")
			return
		}
		if r.Method == "DELETE" {
			delete(f.networks, parts[1])
			w.WriteHeader(204)
			return
		}
		writeJ(w, 200, n)

	case len(parts) == 3 && parts[0] == "networks" && (parts[2] == "connect" || parts[2] == "disconnect"):
		w.WriteHeader(200)

	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "exec":
		c := f.lookup(parts[1])
		if c == nil {
			dkErr(w, 404, "No such container")
			return
		}
		var req struct {
			Cmd         []string
			Env         []string
			User        string
			AttachStdin bool
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.nextID++
		id := fmt.Sprintf("e%d", f.nextID)
		f.execs[id] = &fakeExec{container: c, cmd: req.Cmd, env: req.Env, user: req.User, stdin: req.AttachStdin}
		writeJ(w, 201, map[string]string{"Id": id})

	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "json":
		e, ok := f.execs[parts[1]]
		if !ok {
			dkErr(w, 404, "no such exec")
			return
		}
		writeJ(w, 200, map[string]any{"Running": e.running, "ExitCode": e.exitCode})

	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "start":
		e, ok := f.execs[parts[1]]
		if !ok {
			dkErr(w, 404, "no such exec")
			return
		}
		var req struct{ Detach bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Detach {
			// The background start wrapper: record the command in the log.
			e.container.logs.WriteString("started: " + strings.Join(e.cmd[4:], " ") + "\n")
			w.WriteHeader(200)
			return
		}
		e.running = true
		unlock()
		f.runExec(w, e)

	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "logs":
		c := f.lookup(parts[1])
		if c == nil {
			dkErr(w, 404, "No such container")
			return
		}
		w.WriteHeader(200)
		_ = writeFrame(w, 1, c.logs.Bytes())

	default:
		dkErr(w, 404, "fake: unhandled "+r.Method+" "+p)
	}
}

func writeFrame(w io.Writer, stream byte, p []byte) error {
	var hdr [8]byte
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(p)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(p)
	return err
}

// runExec hijacks the connection and plays a small set of commands.
func (f *fakeDocker) runExec(w http.ResponseWriter, e *fakeExec) {
	conn, buf, err := w.(http.Hijacker).Hijack()
	if err != nil {
		f.t.Errorf("hijack: %v", err)
		return
	}
	defer conn.Close()
	fmt.Fprint(conn, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	var stdin []byte
	if e.stdin {
		stdin, _ = io.ReadAll(buf)
	}
	code := f.play(conn, buf, e, stdin)
	f.mu.Lock()
	e.running, e.exitCode = false, code
	f.mu.Unlock()
}

func (f *fakeDocker) play(conn net.Conn, buf *bufio.ReadWriter, e *fakeExec, stdin []byte) int {
	out := func(s string) { _ = writeFrame(conn, 1, []byte(s)) }
	errOut := func(s string) { _ = writeFrame(conn, 2, []byte(s)) }
	cmd := e.cmd
	switch {
	case cmd[0] == "echo":
		out(strings.Join(cmd[1:], " ") + "\n")
		return 0
	case cmd[0] == "whoami":
		out(e.user + "\n")
		return 0
	case cmd[0] == "fail":
		errOut("boom\n")
		return 3
	case cmd[0] == "big":
		out(strings.Repeat("x", 5000))
		return 0
	case cmd[0] == "sleep":
		// Block until the client hangs up.
		_, _ = io.Copy(io.Discard, buf)
		return 137
	case cmd[0] == "/bin/sh" && len(cmd) >= 5 && cmd[3] == "goflow-kill":
		f.mu.Lock()
		f.kills = append(f.kills, cmd[4])
		f.mu.Unlock()
		return 0
	case cmd[0] == "tar" && cmd[1] == "-x":
		dir := cmd[3]
		tr := tar.NewReader(bytes.NewReader(stdin))
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(tr)
			f.mu.Lock()
			e.container.files[filepath.Join(dir, h.Name)] = b
			f.mu.Unlock()
		}
		return 0
	case cmd[0] == "tar" && cmd[1] == "-c":
		dir, name := cmd[3], strings.TrimPrefix(cmd[6], "./")
		f.mu.Lock()
		b, ok := e.container.files[filepath.Join(dir, name)]
		f.mu.Unlock()
		if !ok {
			errOut("tar: " + name + ": No such file or directory\n")
			return 1
		}
		var tb bytes.Buffer
		tw := tar.NewWriter(&tb)
		_ = tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(b)
		_ = tw.Close()
		out(tb.String())
		return 0
	}
	errOut(cmd[0] + ": not found\n")
	return 127
}

func (f *fakeDocker) setTamper(fn func(*dkContainerJSON)) {
	f.mu.Lock()
	f.tamper = fn
	f.mu.Unlock()
}

func (f *fakeDocker) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.containers)
}

// only returns the one container (as stored).
func (f *fakeDocker) only(t *testing.T) dkContainerJSON {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.containers) != 1 {
		t.Fatalf("%d containers, want 1", len(f.containers))
	}
	for _, c := range f.containers {
		return c.json
	}
	panic("unreachable")
}

func (f *fakeDocker) network(name string) *dkNetworkJSON {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n, ok := f.networks[name]; ok {
		cp := *n
		return &cp
	}
	return nil
}
