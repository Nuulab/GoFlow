package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// Minimal in-memory database/sql/driver for testing sqlstore across dialects without CGo.
type fakeDB struct {
	mu     sync.Mutex
	tables map[string]map[string]fakeRow // table -> id -> row
	seqs   map[string]int64
}

type fakeRow struct {
	id, projectID string
	sortAt        int64
	data          string
}

type fakeDriver struct{ db *fakeDB }

func (d *fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{db: d.db}, nil }

type fakeConn struct{ db *fakeDB }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return &fakeTx{}, nil }

type fakeTx struct{}

func (t *fakeTx) Commit() error   { return nil }
func (t *fakeTx) Rollback() error { return nil }

var (
	reCreate = regexp.MustCompile(`(?i)CREATE TABLE IF NOT EXISTS\s+(\S+)`)
	reInsert = regexp.MustCompile(`(?i)INSERT INTO\s+(\S+)`)
	reSelect = regexp.MustCompile(`(?i)SELECT\s+(data|value)\s+FROM\s+(\S+)`)
	reUpdate = regexp.MustCompile(`(?i)UPDATE\s+(\S+)\s+SET`)
	reDelete = regexp.MustCompile(`(?i)DELETE FROM\s+(\S+)`)
)

func (c *fakeConn) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.db.mu.Lock()
	defer c.db.mu.Unlock()

	if m := reCreate.FindStringSubmatch(q); m != nil {
		if _, ok := c.db.tables[m[1]]; !ok {
			c.db.tables[m[1]] = map[string]fakeRow{}
		}
		return driver.RowsAffected(0), nil
	}
	if m := reInsert.FindStringSubmatch(q); m != nil {
		tbl := m[1]
		if strings.HasSuffix(tbl, "sequences") {
			name := fmt.Sprint(args[0].Value)
			val, _ := args[1].Value.(int64)
			c.db.seqs[name] = val
			return driver.RowsAffected(1), nil
		}
		id := fmt.Sprint(args[0].Value)
		proj := fmt.Sprint(args[1].Value)
		sortAt, _ := args[2].Value.(int64)
		data := fmt.Sprint(args[3].Value)
		c.db.tables[tbl][id] = fakeRow{id: id, projectID: proj, sortAt: sortAt, data: data}
		return driver.RowsAffected(1), nil
	}
	if m := reUpdate.FindStringSubmatch(q); m != nil && strings.HasSuffix(m[1], "sequences") {
		val, _ := args[0].Value.(int64)
		name := fmt.Sprint(args[1].Value)
		c.db.seqs[name] = val
		return driver.RowsAffected(1), nil
	}
	if m := reDelete.FindStringSubmatch(q); m != nil {
		id := fmt.Sprint(args[0].Value)
		delete(c.db.tables[m[1]], id)
		return driver.RowsAffected(1), nil
	}
	return driver.RowsAffected(0), nil
}

func (c *fakeConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.db.mu.Lock()
	defer c.db.mu.Unlock()

	m := reSelect.FindStringSubmatch(q)
	if m == nil {
		return &fakeRows{}, nil
	}
	col, tbl := m[1], m[2]
	if col == "value" {
		name := fmt.Sprint(args[0].Value)
		v, ok := c.db.seqs[name]
		if !ok {
			return &fakeRows{cols: []string{"value"}}, nil
		}
		return &fakeRows{cols: []string{"value"}, rows: [][]driver.Value{{v}}}, nil
	}
	if strings.Contains(q, "WHERE id =") {
		id := fmt.Sprint(args[0].Value)
		r, ok := c.db.tables[tbl][id]
		if !ok {
			return &fakeRows{cols: []string{"data"}}, nil
		}
		return &fakeRows{cols: []string{"data"}, rows: [][]driver.Value{{r.data}}}, nil
	}
	filterProj := ""
	if strings.Contains(q, "WHERE project_id =") && len(args) > 0 {
		filterProj = fmt.Sprint(args[0].Value)
	}
	var list []fakeRow
	for _, r := range c.db.tables[tbl] {
		if filterProj != "" && r.projectID != filterProj {
			continue
		}
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].sortAt != list[j].sortAt {
			return list[i].sortAt < list[j].sortAt
		}
		return list[i].id < list[j].id
	})
	rows := make([][]driver.Value, len(list))
	for i, r := range list {
		rows[i] = []driver.Value{r.data}
	}
	return &fakeRows{cols: []string{"data"}, rows: rows}, nil
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

var (
	regOnce sync.Once
	regDBs  = map[string]*fakeDB{}
	regMu   sync.Mutex
)

func openFakeSQLDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	drvName := "goflow_fakesql_" + name
	regMu.Lock()
	fdb := &fakeDB{tables: map[string]map[string]fakeRow{}, seqs: map[string]int64{}}
	regDBs[drvName] = fdb
	regMu.Unlock()
	sql.Register(drvName, &fakeDriver{db: fdb})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSQLStore_AllDialectsCoreAndExtended(t *testing.T) {
	ctx := context.Background()
	for _, dialect := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		t.Run(string(dialect), func(t *testing.T) {
			db := openFakeSQLDB(t, string(dialect))
			st, err := New(ctx, db, Options{Dialect: dialect})
			if err != nil {
				t.Fatal(err)
			}

			now := time.Now().UTC().Truncate(time.Second)
			proj := &factory.Project{ID: "p1", Key: "GF", Name: "Demo", CreatedAt: now, UpdatedAt: now}
			if err := st.PutProject(ctx, proj); err != nil {
				t.Fatal(err)
			}
			got, err := st.GetProject(ctx, "p1")
			if err != nil || got.Key != "GF" {
				t.Fatalf("get project: %+v %v", got, err)
			}

			n1, err := st.NextSequence(ctx, "wo-p1")
			n2, err2 := st.NextSequence(ctx, "wo-p1")
			if err != nil || err2 != nil || n1 != 1 || n2 != 2 {
				t.Fatalf("sequences: %d %d (%v %v)", n1, n2, err, err2)
			}

			// ExtendedStore: trigger, release, optimization, comprehension debt
			if err := st.PutTriggerRule(ctx, &factory.TriggerRule{ID: "tr1", ProjectID: "p1", Name: "ci", Kind: factory.TriggerCIFailure, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			trs, err := st.ListTriggerRules(ctx, "p1")
			if err != nil || len(trs) != 1 {
				t.Fatalf("list triggers: %v %v", trs, err)
			}

			if err := st.PutRelease(ctx, &factory.Release{ID: "rel1", ProjectID: "p1", Key: "GF-R1", Name: "v1", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			rel, err := st.GetRelease(ctx, "rel1")
			if err != nil || rel.Key != "GF-R1" {
				t.Fatalf("get release: %+v %v", rel, err)
			}

			if err := st.PutOptimization(ctx, &factory.OptimizationProposal{ID: "opt1", ProjectID: "p1", Title: "Tune", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			opts, err := st.ListOptimizations(ctx, "p1")
			if err != nil || len(opts) != 1 {
				t.Fatalf("list optimizations: %v %v", opts, err)
			}

			if err := st.PutComprehensionDebt(ctx, "p1", &factory.ComprehensionDebt{UnreviewedMerges: 3, UnreviewedLines: 120}); err != nil {
				t.Fatal(err)
			}
			debt, err := st.GetComprehensionDebt(ctx, "p1")
			if err != nil || debt.UnreviewedMerges != 3 || debt.UnreviewedLines != 120 {
				t.Fatalf("get debt: %+v %v", debt, err)
			}
		})
	}
}

func TestDetectDialect(t *testing.T) {
	if got := DetectDialect("pgx", ""); got != DialectPostgres {
		t.Errorf("pgx => %s", got)
	}
	if got := DetectDialect("mysql", ""); got != DialectMySQL {
		t.Errorf("mysql => %s", got)
	}
	if got := DetectDialect("sqlite", "file:factory.db"); got != DialectSQLite {
		t.Errorf("sqlite => %s", got)
	}
}
