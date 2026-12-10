package redisstore

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// Minimal RESP2 in-process server for testing redisstore without an external Redis daemon.
type miniRedis struct {
	ln     net.Listener
	mu     sync.Mutex
	hashes map[string]map[string]string
	seqs   map[string]int64
}

func startMiniRedis(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &miniRedis{
		ln:     ln,
		hashes: map[string]map[string]string{},
		seqs:   map[string]int64{},
	}
	go m.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String()
}

func (m *miniRedis) serve() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		go m.handle(conn)
	}
}

func (m *miniRedis) handle(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	for {
		args, err := readRESP(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			fmt.Fprint(w, "+PONG\r\n")
		case "HELLO":
			fmt.Fprint(w, "-ERR unknown command HELLO\r\n")
		case "CLIENT":
			fmt.Fprint(w, "+OK\r\n")
		case "HSET":
			m.mu.Lock()
			h := m.hashes[args[1]]
			if h == nil {
				h = map[string]string{}
				m.hashes[args[1]] = h
			}
			added := 0
			for i := 2; i+1 < len(args); i += 2 {
				if _, exists := h[args[i]]; !exists {
					added++
				}
				h[args[i]] = args[i+1]
			}
			m.mu.Unlock()
			fmt.Fprintf(w, ":%d\r\n", added)
		case "HGET":
			m.mu.Lock()
			val, ok := m.hashes[args[1]][args[2]]
			m.mu.Unlock()
			if !ok {
				fmt.Fprint(w, "$-1\r\n")
			} else {
				fmt.Fprintf(w, "$%d\r\n%s\r\n", len(val), val)
			}
		case "HVALS":
			m.mu.Lock()
			h := m.hashes[args[1]]
			vals := make([]string, 0, len(h))
			for _, v := range h {
				vals = append(vals, v)
			}
			m.mu.Unlock()
			fmt.Fprintf(w, "*%d\r\n", len(vals))
			for _, v := range vals {
				fmt.Fprintf(w, "$%d\r\n%s\r\n", len(v), v)
			}
		case "HDEL":
			m.mu.Lock()
			removed := 0
			if h := m.hashes[args[1]]; h != nil {
				for _, field := range args[2:] {
					if _, ok := h[field]; ok {
						delete(h, field)
						removed++
					}
				}
			}
			m.mu.Unlock()
			fmt.Fprintf(w, ":%d\r\n", removed)
		case "INCR":
			m.mu.Lock()
			m.seqs[args[1]]++
			v := m.seqs[args[1]]
			m.mu.Unlock()
			fmt.Fprintf(w, ":%d\r\n", v)
		default:
			fmt.Fprintf(w, "-ERR unsupported %s\r\n", cmd)
		}
		_ = w.Flush()
	}
}

func readRESP(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		lenLine, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		lenLine = strings.TrimRight(lenLine, "\r\n")
		sz, err := strconv.Atoi(strings.TrimPrefix(lenLine, "$"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:sz]))
	}
	return out, nil
}

func TestRedisStore_CoreAndExtended(t *testing.T) {
	addr := startMiniRedis(t)
	ctx := context.Background()
	st, err := Open(ctx, addr, Options{Prefix: "test:factory"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.PutProject(ctx, &factory.Project{ID: "p1", Key: "GF", Name: "Redis Demo", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	p, err := st.GetProject(ctx, "p1")
	if err != nil || p.Key != "GF" {
		t.Fatalf("get project: %+v %v", p, err)
	}
	n1, _ := st.NextSequence(ctx, "wo-p1")
	n2, _ := st.NextSequence(ctx, "wo-p1")
	if n1 != 1 || n2 != 2 {
		t.Fatalf("sequences: %d, %d", n1, n2)
	}

	// ExtendedStore operations
	if err := st.PutTriggerRule(ctx, &factory.TriggerRule{ID: "tr1", ProjectID: "p1", Name: "ci", Kind: factory.TriggerCIFailure, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	trs, err := st.ListTriggerRules(ctx, "p1")
	if err != nil || len(trs) != 1 {
		t.Fatalf("triggers: %v %v", trs, err)
	}
	if err := st.PutRelease(ctx, &factory.Release{ID: "r1", ProjectID: "p1", Key: "GF-R1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutOptimization(ctx, &factory.OptimizationProposal{ID: "o1", ProjectID: "p1", Title: "Tune", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutComprehensionDebt(ctx, "p1", &factory.ComprehensionDebt{UnreviewedMerges: 2, UnreviewedLines: 80}); err != nil {
		t.Fatal(err)
	}
	debt, err := st.GetComprehensionDebt(ctx, "p1")
	if err != nil || debt.UnreviewedMerges != 2 {
		t.Fatalf("debt: %+v %v", debt, err)
	}
}
