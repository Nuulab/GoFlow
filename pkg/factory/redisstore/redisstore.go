// Package redisstore implements GoFlow Factory's factory.Store and
// factory.ExtendedStore interfaces on Redis, DragonflyDB, or Valkey using
// github.com/redis/go-redis/v9.
package redisstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"

	"github.com/nuulab/goflow/pkg/factory"
)

// Options configure a Redis/DragonflyDB Store.
type Options struct {
	// Prefix namespaces all keys (default "goflow:factory").
	Prefix string
}

// Store implements factory.Store and factory.ExtendedStore on Redis/DragonflyDB/Valkey.
type Store struct {
	client redis.UniversalClient
	prefix string
	owned  bool
}

var (
	_ factory.Store         = (*Store)(nil)
	_ factory.ExtendedStore = (*Store)(nil)
)

// New wraps an existing go-redis client.
func New(client redis.UniversalClient, opts Options) (*Store, error) {
	if client == nil {
		return nil, errors.New("redisstore: nil client")
	}
	prefix := strings.TrimRight(strings.TrimSpace(opts.Prefix), ":")
	if prefix == "" {
		prefix = "goflow:factory"
	}
	return &Store{client: client, prefix: prefix}, nil
}

// Open connects to a Redis / DragonflyDB / Valkey URL (e.g. redis://localhost:6379/0)
// or host:port address.
func Open(ctx context.Context, addrOrURL string, opts Options) (*Store, error) {
	var rOpts *redis.Options
	if strings.Contains(addrOrURL, "://") {
		var err error
		rOpts, err = redis.ParseURL(addrOrURL)
		if err != nil {
			return nil, fmt.Errorf("redisstore parse url: %w", err)
		}
	} else {
		rOpts = &redis.Options{Addr: addrOrURL}
	}
	c := redis.NewClient(rOpts)
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("redisstore ping: %w", err)
	}
	s, err := New(c, opts)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	s.owned = true
	return s, nil
}

// Close closes the underlying Redis client if Open created it.
func (s *Store) Close() error {
	if s.owned && s.client != nil {
		return s.client.Close()
	}
	return nil
}

func (s *Store) hashKey(coll string) string { return s.prefix + ":" + coll }
func (s *Store) seqKey(name string) string  { return s.prefix + ":seq:" + name }

func validID(id string) bool {
	if id == "" || len(id) > 128 || strings.HasPrefix(id, ".") {
		return false
	}
	return !strings.ContainsAny(id, `/\`+"\x00")
}

func notFound(coll, id string) error {
	return fmt.Errorf("%w: %s %q", factory.ErrNotFound, strings.TrimSuffix(coll, "s"), id)
}

func (s *Store) putDoc(ctx context.Context, coll, id string, v any) error {
	if id == "" {
		return fmt.Errorf("%w: %s record without id", factory.ErrValidation, coll)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.client.HSet(ctx, s.hashKey(coll), id, raw).Err()
}

func getDoc[T any](ctx context.Context, s *Store, coll, id string) (*T, error) {
	if !validID(id) {
		return nil, notFound(coll, id)
	}
	raw, err := s.client.HGet(ctx, s.hashKey(coll), id).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, notFound(coll, id)
	}
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("redisstore decode %s/%s: %w", coll, id, err)
	}
	return &v, nil
}

func listDocs[T any](ctx context.Context, s *Store, coll string) ([]*T, error) {
	vals, err := s.client.HVals(ctx, s.hashKey(coll)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]*T, 0, len(vals))
	for _, raw := range vals {
		var v T
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			continue
		}
		out = append(out, &v)
	}
	return out, nil
}

func (s *Store) delDoc(ctx context.Context, coll, id string) error {
	if !validID(id) {
		return nil
	}
	return s.client.HDel(ctx, s.hashKey(coll), id).Err()
}

/* ───────────────────────── factory.Store ───────────────────────── */

func (s *Store) PutProject(ctx context.Context, p *factory.Project) error {
	return s.putDoc(ctx, "projects", p.ID, p)
}
func (s *Store) GetProject(ctx context.Context, id string) (*factory.Project, error) {
	return getDoc[factory.Project](ctx, s, "projects", id)
}
func (s *Store) ListProjects(ctx context.Context) ([]*factory.Project, error) {
	ps, err := listDocs[factory.Project](ctx, s, "projects")
	sort.Slice(ps, func(i, j int) bool { return ps[i].CreatedAt.Before(ps[j].CreatedAt) })
	return ps, err
}
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	return s.delDoc(ctx, "projects", id)
}

func (s *Store) PutWorkOrder(ctx context.Context, wo *factory.WorkOrder) error {
	return s.putDoc(ctx, "work_orders", wo.ID, wo)
}
func (s *Store) GetWorkOrder(ctx context.Context, id string) (*factory.WorkOrder, error) {
	return getDoc[factory.WorkOrder](ctx, s, "work_orders", id)
}
func (s *Store) ListWorkOrders(ctx context.Context, projectID string) ([]*factory.WorkOrder, error) {
	all, err := listDocs[factory.WorkOrder](ctx, s, "work_orders")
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
func (s *Store) DeleteWorkOrder(ctx context.Context, id string) error {
	return s.delDoc(ctx, "work_orders", id)
}

func (s *Store) PutMission(ctx context.Context, m *factory.Mission) error {
	return s.putDoc(ctx, "missions", m.ID, m)
}
func (s *Store) GetMission(ctx context.Context, id string) (*factory.Mission, error) {
	return getDoc[factory.Mission](ctx, s, "missions", id)
}
func (s *Store) ListMissions(ctx context.Context) ([]*factory.Mission, error) {
	ms, err := listDocs[factory.Mission](ctx, s, "missions")
	sort.Slice(ms, func(i, j int) bool { return ms[i].CreatedAt.Before(ms[j].CreatedAt) })
	return ms, err
}

func (s *Store) PutReceipt(ctx context.Context, r *factory.Receipt) error {
	return s.putDoc(ctx, "receipts", r.ID, r)
}
func (s *Store) GetReceipt(ctx context.Context, id string) (*factory.Receipt, error) {
	return getDoc[factory.Receipt](ctx, s, "receipts", id)
}

func (s *Store) PutApproval(ctx context.Context, a *factory.Approval) error {
	return s.putDoc(ctx, "approvals", a.ID, a)
}
func (s *Store) GetApproval(ctx context.Context, id string) (*factory.Approval, error) {
	return getDoc[factory.Approval](ctx, s, "approvals", id)
}
func (s *Store) ListApprovals(ctx context.Context) ([]*factory.Approval, error) {
	as, err := listDocs[factory.Approval](ctx, s, "approvals")
	sort.Slice(as, func(i, j int) bool { return as[i].RequestedAt.Before(as[j].RequestedAt) })
	return as, err
}

func (s *Store) NextSequence(ctx context.Context, name string) (int, error) {
	n, err := s.client.Incr(ctx, s.seqKey(name)).Result()
	return int(n), err
}

/* ───────────────────────── factory.ExtendedStore ───────────────────────── */

func (s *Store) PutTriggerRule(ctx context.Context, r *factory.TriggerRule) error {
	return s.putDoc(ctx, "triggers", r.ID, r)
}
func (s *Store) GetTriggerRule(ctx context.Context, id string) (*factory.TriggerRule, error) {
	return getDoc[factory.TriggerRule](ctx, s, "triggers", id)
}
func (s *Store) ListTriggerRules(ctx context.Context, projectID string) ([]*factory.TriggerRule, error) {
	all, err := listDocs[factory.TriggerRule](ctx, s, "triggers")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if projectID == "" || r.ProjectID == projectID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}
func (s *Store) DeleteTriggerRule(ctx context.Context, id string) error {
	return s.delDoc(ctx, "triggers", id)
}

func (s *Store) PutRelease(ctx context.Context, rel *factory.Release) error {
	return s.putDoc(ctx, "releases", rel.ID, rel)
}
func (s *Store) GetRelease(ctx context.Context, id string) (*factory.Release, error) {
	return getDoc[factory.Release](ctx, s, "releases", id)
}
func (s *Store) ListReleases(ctx context.Context, projectID string) ([]*factory.Release, error) {
	all, err := listDocs[factory.Release](ctx, s, "releases")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if projectID == "" || r.ProjectID == projectID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) PutOptimization(ctx context.Context, p *factory.OptimizationProposal) error {
	return s.putDoc(ctx, "optimizations", p.ID, p)
}
func (s *Store) GetOptimization(ctx context.Context, id string) (*factory.OptimizationProposal, error) {
	return getDoc[factory.OptimizationProposal](ctx, s, "optimizations", id)
}
func (s *Store) ListOptimizations(ctx context.Context, projectID string) ([]*factory.OptimizationProposal, error) {
	all, err := listDocs[factory.OptimizationProposal](ctx, s, "optimizations")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, p := range all {
		if projectID == "" || p.ProjectID == projectID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) PutComprehensionDebt(ctx context.Context, projectID string, d *factory.ComprehensionDebt) error {
	return s.putDoc(ctx, "comprehension_debt", projectID, d)
}
func (s *Store) GetComprehensionDebt(ctx context.Context, projectID string) (*factory.ComprehensionDebt, error) {
	d, err := getDoc[factory.ComprehensionDebt](ctx, s, "comprehension_debt", projectID)
	if errors.Is(err, factory.ErrNotFound) {
		return &factory.ComprehensionDebt{}, nil
	}
	return d, err
}
