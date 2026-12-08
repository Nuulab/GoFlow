package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Store persists the factory's records. Implementations return copies: a
// caller may change what it gets without affecting the store. Get methods
// return an error wrapping ErrNotFound for unknown ids.
type Store interface {
	PutProject(ctx context.Context, p *Project) error
	GetProject(ctx context.Context, id string) (*Project, error)
	ListProjects(ctx context.Context) ([]*Project, error)
	DeleteProject(ctx context.Context, id string) error

	PutWorkOrder(ctx context.Context, wo *WorkOrder) error
	GetWorkOrder(ctx context.Context, id string) (*WorkOrder, error)
	// ListWorkOrders lists a project's work orders, or every work order when
	// projectID is "".
	ListWorkOrders(ctx context.Context, projectID string) ([]*WorkOrder, error)
	DeleteWorkOrder(ctx context.Context, id string) error

	PutMission(ctx context.Context, m *Mission) error
	GetMission(ctx context.Context, id string) (*Mission, error)
	ListMissions(ctx context.Context) ([]*Mission, error)

	PutReceipt(ctx context.Context, r *Receipt) error
	GetReceipt(ctx context.Context, id string) (*Receipt, error)

	PutApproval(ctx context.Context, a *Approval) error
	GetApproval(ctx context.Context, id string) (*Approval, error)
	ListApprovals(ctx context.Context) ([]*Approval, error)

	// NextSequence increments and returns the named counter (1, 2, ...).
	NextSequence(ctx context.Context, name string) (int, error)
}

// Collections.
const (
	collProjects   = "projects"
	collWorkOrders = "work_orders"
	collMissions   = "missions"
	collReceipts   = "receipts"
	collApprovals  = "approvals"
	collSequences  = "sequences"
)

// backend stores JSON documents by collection and id.
type backend interface {
	put(coll, id string, data []byte) error
	get(coll, id string) ([]byte, error) // nil, nil when missing
	list(coll string) ([][]byte, error)
	del(coll, id string) error
}

// docStore implements Store on a backend. Every record is stored as JSON, so
// reads always return fresh copies.
type docStore struct {
	mu sync.Mutex // serializes sequences
	b  backend
}

// NewMemoryStore returns an in-memory Store.
func NewMemoryStore() Store {
	return &docStore{b: &memBackend{data: map[string]map[string][]byte{}}}
}

// NewFileStore returns a Store that keeps one JSON file per record under
// dir/<collection>/<id>.json. Writes are atomic (temp file + rename); AppleDouble
// "._*" files and other non-record files are ignored.
func NewFileStore(dir string) (Store, error) {
	if dir == "" {
		return nil, errorf(ErrValidation, "file store needs a directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("factory store: %w", err)
	}
	return &docStore{b: &fileBackend{dir: dir}}, nil
}

func putDoc[T any](s *docStore, coll, id string, v *T) error {
	if id == "" {
		return errorf(ErrValidation, "%s record without id", coll)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.b.put(coll, id, data)
}

func getDoc[T any](s *docStore, coll, id string) (*T, error) {
	if !validID(id) {
		return nil, errorf(ErrNotFound, "%s %q", strings.TrimSuffix(coll, "s"), id)
	}
	data, err := s.b.get(coll, id)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, errorf(ErrNotFound, "%s %q", strings.TrimSuffix(coll, "s"), id)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("factory store: decode %s/%s: %w", coll, id, err)
	}
	return &v, nil
}

func listDocs[T any](s *docStore, coll string) ([]*T, error) {
	raw, err := s.b.list(coll)
	if err != nil {
		return nil, err
	}
	out := make([]*T, 0, len(raw))
	for _, data := range raw {
		var v T
		if err := json.Unmarshal(data, &v); err != nil {
			continue // a corrupt or foreign file is skipped, not fatal
		}
		out = append(out, &v)
	}
	return out, nil
}

func (s *docStore) PutProject(_ context.Context, p *Project) error {
	return putDoc(s, collProjects, p.ID, p)
}
func (s *docStore) GetProject(_ context.Context, id string) (*Project, error) {
	return getDoc[Project](s, collProjects, id)
}
func (s *docStore) ListProjects(_ context.Context) ([]*Project, error) {
	ps, err := listDocs[Project](s, collProjects)
	sort.Slice(ps, func(i, j int) bool { return ps[i].CreatedAt.Before(ps[j].CreatedAt) })
	return ps, err
}
func (s *docStore) DeleteProject(_ context.Context, id string) error {
	return s.b.del(collProjects, id)
}

func (s *docStore) PutWorkOrder(_ context.Context, wo *WorkOrder) error {
	return putDoc(s, collWorkOrders, wo.ID, wo)
}
func (s *docStore) GetWorkOrder(_ context.Context, id string) (*WorkOrder, error) {
	return getDoc[WorkOrder](s, collWorkOrders, id)
}
func (s *docStore) ListWorkOrders(_ context.Context, projectID string) ([]*WorkOrder, error) {
	all, err := listDocs[WorkOrder](s, collWorkOrders)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, wo := range all {
		if projectID == "" || wo.ProjectID == projectID {
			out = append(out, wo)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}
func (s *docStore) DeleteWorkOrder(_ context.Context, id string) error {
	return s.b.del(collWorkOrders, id)
}

func (s *docStore) PutMission(_ context.Context, m *Mission) error {
	return putDoc(s, collMissions, m.ID, m)
}
func (s *docStore) GetMission(_ context.Context, id string) (*Mission, error) {
	return getDoc[Mission](s, collMissions, id)
}
func (s *docStore) ListMissions(_ context.Context) ([]*Mission, error) {
	ms, err := listDocs[Mission](s, collMissions)
	sort.Slice(ms, func(i, j int) bool { return ms[i].CreatedAt.Before(ms[j].CreatedAt) })
	return ms, err
}

func (s *docStore) PutReceipt(_ context.Context, r *Receipt) error {
	return putDoc(s, collReceipts, r.ID, r)
}
func (s *docStore) GetReceipt(_ context.Context, id string) (*Receipt, error) {
	return getDoc[Receipt](s, collReceipts, id)
}

func (s *docStore) PutApproval(_ context.Context, a *Approval) error {
	return putDoc(s, collApprovals, a.ID, a)
}
func (s *docStore) GetApproval(_ context.Context, id string) (*Approval, error) {
	return getDoc[Approval](s, collApprovals, id)
}
func (s *docStore) ListApprovals(_ context.Context) ([]*Approval, error) {
	as, err := listDocs[Approval](s, collApprovals)
	sort.Slice(as, func(i, j int) bool { return as[i].RequestedAt.Before(as[j].RequestedAt) })
	return as, err
}

func (s *docStore) NextSequence(_ context.Context, name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := sanitizeSeqName(name)
	var cur struct {
		Value int `json:"value"`
	}
	data, err := s.b.get(collSequences, id)
	if err != nil {
		return 0, err
	}
	if data != nil {
		if err := json.Unmarshal(data, &cur); err != nil {
			return 0, fmt.Errorf("factory store: sequence %s: %w", name, err)
		}
	}
	cur.Value++
	data, _ = json.Marshal(cur)
	if err := s.b.put(collSequences, id, data); err != nil {
		return 0, err
	}
	return cur.Value, nil
}

func sanitizeSeqName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// validID guards file names: ids are generated by the factory, so anything
// with a path separator or a leading dot is refused.
func validID(id string) bool {
	if id == "" || len(id) > 128 || strings.HasPrefix(id, ".") {
		return false
	}
	return !strings.ContainsAny(id, `/\`+"\x00")
}

/* ───────────────────────── memory backend ───────────────────────── */

type memBackend struct {
	mu   sync.RWMutex
	data map[string]map[string][]byte
}

func (m *memBackend) put(coll, id string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data[coll] == nil {
		m.data[coll] = map[string][]byte{}
	}
	m.data[coll][id] = append([]byte(nil), data...)
	return nil
}

func (m *memBackend) get(coll, id string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.data[coll][id]
	if !ok {
		return nil, nil
	}
	return append([]byte(nil), d...), nil
}

func (m *memBackend) list(coll string) ([][]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([][]byte, 0, len(m.data[coll]))
	for _, d := range m.data[coll] {
		out = append(out, append([]byte(nil), d...))
	}
	return out, nil
}

func (m *memBackend) del(coll, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data[coll], id)
	return nil
}

/* ───────────────────────── file backend ───────────────────────── */

type fileBackend struct {
	dir string
	mu  sync.Mutex // serializes writes within this process
}

func (f *fileBackend) path(coll, id string) (string, error) {
	if !validID(id) {
		return "", errorf(ErrValidation, "invalid record id %q", id)
	}
	return filepath.Join(f.dir, coll, id+".json"), nil
}

func (f *fileBackend) put(coll, id string, data []byte) error {
	path, err := f.path(coll, id)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeFileAtomic(path, data, 0o600)
}

func (f *fileBackend) get(coll, id string) ([]byte, error) {
	path, err := f.path(coll, id)
	if err != nil {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (f *fileBackend) list(coll string) ([][]byte, error) {
	entries, err := os.ReadDir(filepath.Join(f.dir, coll))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, e := range entries {
		name := e.Name()
		// Skip AppleDouble files (exFAT/macOS), temp files and anything else.
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(f.dir, coll, name))
		if err != nil {
			continue
		}
		out = append(out, data)
	}
	return out, nil
}

func (f *fileBackend) del(coll, id string) error {
	path, err := f.path(coll, id)
	if err != nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// writeFileAtomic writes data to a temp file in the same directory, syncs
// it and renames it over path, so readers never see a partial record.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
