package pgstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nuulab/goflow/pkg/factory"
)

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

/* ───────────────────────── unit (no database) ───────────────────────── */

func TestRenderAndValidation(t *testing.T) {
	s := &Store{schema: "goflow_factory"}
	got := s.render(`CREATE TABLE {{work_orders}} (x int); SELECT * FROM {{sequences}}`)
	if got != `CREATE TABLE "goflow_factory"."work_orders" (x int); SELECT * FROM "goflow_factory"."sequences"` {
		t.Fatal(got)
	}
	for _, m := range migrations {
		if strings.Contains(s.render(m), "{{") {
			t.Fatalf("unrendered placeholder in %s", m)
		}
	}
	if _, err := New(context.Background(), &pgxpool.Pool{}, Options{Schema: `bad"; drop`, SkipMigrate: true}); err == nil {
		t.Fatal("bad schema accepted")
	}
	if _, err := New(context.Background(), nil, Options{}); err == nil {
		t.Fatal("nil pool accepted")
	}
	for _, id := range []string{"", "../escape", ".hidden", "a/b", strings.Repeat("x", 129)} {
		if validID(id) {
			t.Errorf("%q valid", id)
		}
	}
	if _, err := rowFor(Projects, "not a record"); !errors.Is(err, factory.ErrValidation) {
		t.Fatal(err)
	}
	if !sortTime(time.Time{}).Equal(time.Unix(0, 0)) {
		t.Fatal("zero sort time")
	}
}

/* ───────────────────────── PostgreSQL (gated) ───────────────────────── */

// testStore returns a Store on a fresh schema of GOFLOW_TEST_POSTGRES_URL,
// dropped when the test ends.
func testStore(t *testing.T) *Store {
	url := os.Getenv("GOFLOW_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("set GOFLOW_TEST_POSTGRES_URL to run the PostgreSQL tests")
	}
	ctx := context.Background()
	schema := "goflow_test_" + newID()
	s, err := Open(ctx, url, Options{Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+schema+`" CASCADE`)
		s.Close()
	})
	return s
}

// TestStoreRoundTrip mirrors pkg/factory's TestStoreRoundTrip for the
// memory and file stores, so the three behave the same.
func TestStoreRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	p := &factory.Project{ID: newID(), Key: "GF", Name: "GoFlow", CreatedAt: time.Now()}
	if err := s.PutProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, p.ID)
	if err != nil || got.Key != "GF" {
		t.Fatalf("%v %+v", err, got)
	}
	got.Name = "changed"
	again, _ := s.GetProject(ctx, p.ID)
	if again.Name != "GoFlow" {
		t.Fatal("the store returned a shared object")
	}
	if _, err := s.GetProject(ctx, "missing"); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.GetProject(ctx, "../escape"); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("path id: %v", err)
	}

	for i := 0; i < 3; i++ {
		wo := &factory.WorkOrder{ID: newID(), ProjectID: p.ID, CreatedAt: time.Now().Add(time.Duration(i) * time.Second)}
		_ = s.PutWorkOrder(ctx, wo)
	}
	_ = s.PutWorkOrder(ctx, &factory.WorkOrder{ID: newID(), ProjectID: "other"})
	wos, _ := s.ListWorkOrders(ctx, p.ID)
	all, _ := s.ListWorkOrders(ctx, "")
	if len(wos) != 3 || len(all) != 4 || wos[0].CreatedAt.After(wos[2].CreatedAt) {
		t.Fatalf("%d of %d", len(wos), len(all))
	}
	if err := s.DeleteWorkOrder(ctx, wos[0].ID); err != nil {
		t.Fatal(err)
	}
	if wos, _ = s.ListWorkOrders(ctx, p.ID); len(wos) != 2 {
		t.Fatalf("after delete: %d", len(wos))
	}

	var wg sync.WaitGroup
	seen := sync.Map{}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := s.NextSequence(ctx, "wo-"+p.ID)
			if err != nil {
				t.Error(err)
			}
			if _, dup := seen.LoadOrStore(n, true); dup {
				t.Errorf("duplicate sequence %d", n)
			}
		}()
	}
	wg.Wait()
	if n, _ := s.NextSequence(ctx, "wo-"+p.ID); n != 21 {
		t.Fatalf("sequence %d", n)
	}
}

func TestStoreRecords(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	m := &factory.Mission{ID: newID(), Key: "GF-M1", Status: factory.MissionDraft, CreatedAt: now,
		Stages: []factory.Stage{{Name: factory.StagePlan, Status: factory.StagePending}}}
	if err := s.PutMission(ctx, m); err != nil {
		t.Fatal(err)
	}
	m2 := &factory.Mission{ID: newID(), Key: "GF-M2", CreatedAt: now.Add(-time.Hour)}
	_ = s.PutMission(ctx, m2)
	ms, err := s.ListMissions(ctx)
	if err != nil || len(ms) != 2 || ms[0].Key != "GF-M2" || len(ms[1].Stages) != 1 {
		t.Fatalf("%v %+v", err, ms)
	}
	rc := &factory.Receipt{ID: newID(), MissionID: m.ID, HeadSHA: "abc", Verdict: factory.VerdictPass, CreatedAt: now,
		Checks: []factory.CheckResult{{Name: "test", Status: factory.CheckPass}}}
	if err := s.PutReceipt(ctx, rc); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetReceipt(ctx, rc.ID); err != nil || got.Checks[0].Name != "test" || !got.CreatedAt.Equal(now) {
		t.Fatalf("%v %+v", err, got)
	}
	a := &factory.Approval{ID: newID(), MissionID: m.ID, Status: factory.ApprovalPending, RequestedAt: now}
	_ = s.PutApproval(ctx, a)
	if as, _ := s.ListApprovals(ctx); len(as) != 1 || as[0].Status != factory.ApprovalPending {
		t.Fatalf("%+v", as)
	}
	if err := s.PutProject(ctx, &factory.Project{}); !errors.Is(err, factory.ErrValidation) {
		t.Fatalf("empty id: %v", err)
	}
	if err := s.DeleteProject(ctx, "never"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.SchemaVersion(ctx); v != len(migrations) {
		t.Fatalf("schema version %d", v)
	}
	// Migrate again is a no-op; a second store on the same schema sees the data.
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s2, err := New(ctx, s.pool, Options{Schema: s.schema})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s2.GetMission(ctx, m.ID); err != nil || got.Key != "GF-M1" {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestOptimisticConcurrency(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	wo := &factory.WorkOrder{ID: newID(), ProjectID: "p", Title: "v1", Status: factory.WONew, CreatedAt: time.Now()}
	v, err := s.PutIfVersion(ctx, WorkOrders, wo, 0)
	if err != nil || v != 1 {
		t.Fatalf("%d %v", v, err)
	}
	if _, err := s.PutIfVersion(ctx, WorkOrders, wo, 0); !errors.Is(err, factory.ErrConflict) {
		t.Fatalf("second create: %v", err)
	}
	wo.Title = "v2"
	if v, err = s.PutIfVersion(ctx, WorkOrders, wo, 1); err != nil || v != 2 {
		t.Fatalf("%d %v", v, err)
	}
	wo.Title = "stale"
	if _, err := s.PutIfVersion(ctx, WorkOrders, wo, 1); !errors.Is(err, factory.ErrConflict) {
		t.Fatalf("stale write: %v", err)
	}
	if got, _ := s.GetWorkOrder(ctx, wo.ID); got.Title != "v2" {
		t.Fatalf("stale write landed: %q", got.Title)
	}
	// A plain Put still overwrites (root semantics) and bumps the version.
	_ = s.PutWorkOrder(ctx, &factory.WorkOrder{ID: wo.ID, ProjectID: "p", Title: "put"})
	if v, _ := s.Version(ctx, WorkOrders, wo.ID); v != 3 {
		t.Fatalf("version %d", v)
	}

	// 20 concurrent read-modify-writes all land.
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.UpdateWorkOrder(ctx, wo.ID, func(w *factory.WorkOrder) error {
				w.Labels = append(w.Labels, "x")
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, _ := s.GetWorkOrder(ctx, wo.ID)
	if len(got.Labels) != 20 {
		t.Fatalf("lost updates: %d labels", len(got.Labels))
	}
	// Deciding an approval exactly once.
	a := &factory.Approval{ID: newID(), Status: factory.ApprovalPending, RequestedAt: time.Now()}
	_ = s.PutApproval(ctx, a)
	decided := 0
	var mu sync.Mutex
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.UpdateApproval(ctx, a.ID, func(ap *factory.Approval) error {
				if ap.Status != factory.ApprovalPending {
					return factory.ErrInvalidTransition
				}
				ap.Status, ap.DecidedBy = factory.ApprovalApproved, "person"
				return nil
			})
			if err == nil {
				mu.Lock()
				decided++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if decided != 1 {
		t.Fatalf("approval decided %d times", decided)
	}
	if _, err := s.UpdateMission(ctx, "missing", func(*factory.Mission) error { return nil }); !errors.Is(err, factory.ErrNotFound) {
		t.Fatal(err)
	}
}
