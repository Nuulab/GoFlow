package factory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStores(t *testing.T) map[string]Store {
	fs, err := NewFileStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]Store{"memory": NewMemoryStore(), "file": fs}
}

func TestStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	for name, s := range testStores(t) {
		t.Run(name, func(t *testing.T) {
			p := &Project{ID: newID(), Key: "GF", Name: "GoFlow", CreatedAt: time.Now()}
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
			if _, err := s.GetProject(ctx, "missing"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing: %v", err)
			}
			if _, err := s.GetProject(ctx, "../escape"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("path id: %v", err)
			}

			for i := 0; i < 3; i++ {
				wo := &WorkOrder{ID: newID(), ProjectID: p.ID, CreatedAt: time.Now().Add(time.Duration(i) * time.Second)}
				_ = s.PutWorkOrder(ctx, wo)
			}
			_ = s.PutWorkOrder(ctx, &WorkOrder{ID: newID(), ProjectID: "other"})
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
		})
	}
}

func TestFileStoreIgnoresAppleDouble(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	s, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m := &Mission{ID: newID(), Key: "GF-M1", Status: MissionDraft}
	if err := s.PutMission(ctx, m); err != nil {
		t.Fatal(err)
	}
	// exFAT/macOS AppleDouble companions and stray files.
	_ = os.WriteFile(filepath.Join(dir, "missions", "._"+m.ID+".json"), []byte{0, 5, 22, 7, 0, 2}, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "missions", ".tmp-x.json-123"), []byte("{"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "missions", "notes.txt"), []byte("hi"), 0o600)
	ms, err := s.ListMissions(ctx)
	if err != nil || len(ms) != 1 || ms[0].Key != "GF-M1" {
		t.Fatalf("%v %d", err, len(ms))
	}
	// Atomic write: no temp files left behind, mode 0600.
	entries, _ := os.ReadDir(filepath.Join(dir, "missions"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") && e.Name() != ".tmp-x.json-123" {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
	info, _ := os.Stat(filepath.Join(dir, "missions", m.ID+".json"))
	if info.Mode().Perm() != 0o600 {
		t.Errorf("record mode %v", info.Mode().Perm())
	}

	// A second store on the same directory sees the record (persistence).
	s2, _ := NewFileStore(dir)
	got, err := s2.GetMission(ctx, m.ID)
	if err != nil || got.Key != "GF-M1" {
		t.Fatalf("%v %+v", err, got)
	}
}
