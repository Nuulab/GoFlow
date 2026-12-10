package factory

import (
	"context"
	"sort"
)

// ExtendedStore persists records introduced for multi-mode factories:
// TriggerRules, Releases, OptimizationProposals, and Dark Factory ComprehensionDebt.
//
// Both NewMemoryStore() and NewFileStore() implement ExtendedStore automatically.
// Custom Store implementations (such as pgstore) remain 100% source-compatible:
// Factory attaches an in-memory ExtendedStore fallback when Store does not implement it.
type ExtendedStore interface {
	PutTriggerRule(ctx context.Context, r *TriggerRule) error
	GetTriggerRule(ctx context.Context, id string) (*TriggerRule, error)
	ListTriggerRules(ctx context.Context, projectID string) ([]*TriggerRule, error)
	DeleteTriggerRule(ctx context.Context, id string) error

	PutRelease(ctx context.Context, rel *Release) error
	GetRelease(ctx context.Context, id string) (*Release, error)
	ListReleases(ctx context.Context, projectID string) ([]*Release, error)

	PutOptimization(ctx context.Context, p *OptimizationProposal) error
	GetOptimization(ctx context.Context, id string) (*OptimizationProposal, error)
	ListOptimizations(ctx context.Context, projectID string) ([]*OptimizationProposal, error)

	PutComprehensionDebt(ctx context.Context, projectID string, d *ComprehensionDebt) error
	GetComprehensionDebt(ctx context.Context, projectID string) (*ComprehensionDebt, error)
}

const (
	collTriggers      = "triggers"
	collReleases      = "releases"
	collOptimizations = "optimizations"
	collDebt          = "comprehension_debt"
)

var _ ExtendedStore = (*docStore)(nil)

func newMemoryExtendedStore() ExtendedStore {
	return &docStore{b: &memBackend{data: map[string]map[string][]byte{}}}
}

func (s *docStore) PutTriggerRule(_ context.Context, r *TriggerRule) error {
	return putDoc(s, collTriggers, r.ID, r)
}

func (s *docStore) GetTriggerRule(_ context.Context, id string) (*TriggerRule, error) {
	return getDoc[TriggerRule](s, collTriggers, id)
}

func (s *docStore) ListTriggerRules(_ context.Context, projectID string) ([]*TriggerRule, error) {
	all, err := listDocs[TriggerRule](s, collTriggers)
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

func (s *docStore) DeleteTriggerRule(_ context.Context, id string) error {
	return s.b.del(collTriggers, id)
}

func (s *docStore) PutRelease(_ context.Context, rel *Release) error {
	return putDoc(s, collReleases, rel.ID, rel)
}

func (s *docStore) GetRelease(_ context.Context, id string) (*Release, error) {
	return getDoc[Release](s, collReleases, id)
}

func (s *docStore) ListReleases(_ context.Context, projectID string) ([]*Release, error) {
	all, err := listDocs[Release](s, collReleases)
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

func (s *docStore) PutOptimization(_ context.Context, p *OptimizationProposal) error {
	return putDoc(s, collOptimizations, p.ID, p)
}

func (s *docStore) GetOptimization(_ context.Context, id string) (*OptimizationProposal, error) {
	return getDoc[OptimizationProposal](s, collOptimizations, id)
}

func (s *docStore) ListOptimizations(_ context.Context, projectID string) ([]*OptimizationProposal, error) {
	all, err := listDocs[OptimizationProposal](s, collOptimizations)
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

func (s *docStore) PutComprehensionDebt(_ context.Context, projectID string, d *ComprehensionDebt) error {
	return putDoc(s, collDebt, projectID, d)
}

func (s *docStore) GetComprehensionDebt(_ context.Context, projectID string) (*ComprehensionDebt, error) {
	d, err := getDoc[ComprehensionDebt](s, collDebt, projectID)
	if err != nil {
		return &ComprehensionDebt{}, nil
	}
	return d, nil
}
