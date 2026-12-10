// Package sqlstore provides a universal database/sql implementation of GoFlow
// Factory's factory.Store and factory.ExtendedStore interfaces.
//
// It works with any Go database/sql driver across SQLite (modernc.org/sqlite,
// mattn/go-sqlite3, Turso/libSQL), MySQL / MariaDB / TiDB / PlanetScale
// (go-sql-driver/mysql), and PostgreSQL / CockroachDB (pgx/stdlib, lib/pq)
// without pulling any CGo or driver dependency into GoFlow itself.
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// Dialect controls placeholder syntax, column types, and UPSERT statements.
type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
	DialectMySQL    Dialect = "mysql"
)

// Options configure a sqlstore.Store.
type Options struct {
	// Dialect selects SQL syntax: sqlite (default), postgres, or mysql.
	Dialect Dialect
	// TablePrefix prefixes every table name (default "goflow_factory_").
	TablePrefix string
	// SkipMigrate skips running schema migrations in New.
	SkipMigrate bool
}

// Store implements factory.Store and factory.ExtendedStore over any *sql.DB.
type Store struct {
	db      *sql.DB
	dialect Dialect
	prefix  string
	owned   bool
	seqMu   sync.Mutex
}

var (
	_ factory.Store         = (*Store)(nil)
	_ factory.ExtendedStore = (*Store)(nil)
)

var prefixRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,40}$`)

// New wraps an existing *sql.DB and runs idempotent table migrations unless SkipMigrate is set.
func New(ctx context.Context, db *sql.DB, opts Options) (*Store, error) {
	if db == nil {
		return nil, errors.New("sqlstore: nil *sql.DB")
	}
	dialect := opts.Dialect
	if dialect == "" {
		dialect = DialectSQLite
	}
	switch dialect {
	case DialectSQLite, DialectPostgres, DialectMySQL:
	default:
		return nil, fmt.Errorf("sqlstore: unsupported dialect %q (want sqlite, postgres, or mysql)", dialect)
	}
	prefix := opts.TablePrefix
	if prefix == "" {
		prefix = "goflow_factory_"
	}
	if !prefixRe.MatchString(prefix) {
		return nil, fmt.Errorf("sqlstore: invalid table prefix %q", prefix)
	}
	s := &Store{db: db, dialect: dialect, prefix: prefix}
	if !opts.SkipMigrate {
		if err := s.Migrate(ctx); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Open opens a database/sql connection using the named registered driver
// (e.g. "sqlite", "sqlite3", "mysql", "pgx", "postgres", "libsql") and wraps it.
func Open(ctx context.Context, driverName, dsn string, opts Options) (*Store, error) {
	if opts.Dialect == "" {
		opts.Dialect = DetectDialect(driverName, dsn)
	}
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlstore open %s: %w", driverName, err)
	}
	s, err := New(ctx, db, opts)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s.owned = true
	return s, nil
}

// DetectDialect infers a Dialect from a driver name or DSN.
func DetectDialect(driverName, dsn string) Dialect {
	d := strings.ToLower(strings.TrimSpace(driverName))
	u := strings.ToLower(strings.TrimSpace(dsn))
	switch {
	case strings.Contains(d, "postgres") || strings.Contains(d, "pgx") || strings.HasPrefix(u, "postgres://") || strings.HasPrefix(u, "postgresql://"):
		return DialectPostgres
	case strings.Contains(d, "mysql") || strings.Contains(d, "mariadb") || strings.HasPrefix(u, "mysql://"):
		return DialectMySQL
	default:
		return DialectSQLite
	}
}

// Close closes the underlying *sql.DB if Open created it.
func (s *Store) Close() error {
	if s.owned && s.db != nil {
		return s.db.Close()
	}
	return nil
}

// DB returns the underlying *sql.DB.
func (s *Store) DB() *sql.DB { return s.db }

// Dialect returns the configured SQL dialect.
func (s *Store) Dialect() Dialect { return s.dialect }

func (s *Store) tbl(name string) string { return s.prefix + name }

func (s *Store) ph(i int) string {
	if s.dialect == DialectPostgres {
		return fmt.Sprintf("$%d", i)
	}
	return "?"
}

// Migrate creates the core and extended factory tables if they do not exist.
func (s *Store) Migrate(ctx context.Context) error {
	keyType := "TEXT"
	bodyType := "TEXT"
	if s.dialect == DialectMySQL {
		keyType = "VARCHAR(191)"
		bodyType = "LONGTEXT"
	} else if s.dialect == DialectPostgres {
		bodyType = "JSONB"
	}

	docTables := []string{
		"projects",
		"work_orders",
		"missions",
		"receipts",
		"approvals",
		"triggers",
		"releases",
		"optimizations",
		"comprehension_debt",
	}
	for _, name := range docTables {
		q := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s (
				id %s PRIMARY KEY,
				project_id %s NOT NULL DEFAULT '',
				sort_at BIGINT NOT NULL DEFAULT 0,
				data %s NOT NULL
			)`,
			s.tbl(name), keyType, keyType, bodyType,
		)
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("sqlstore migrate %s: %w", name, err)
		}
	}

	seqQ := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (
			name %s PRIMARY KEY,
			value BIGINT NOT NULL DEFAULT 0
		)`,
		s.tbl("sequences"), keyType,
	)
	if _, err := s.db.ExecContext(ctx, seqQ); err != nil {
		return fmt.Errorf("sqlstore migrate sequences: %w", err)
	}
	return nil
}

func validID(id string) bool {
	if id == "" || len(id) > 128 || strings.HasPrefix(id, ".") {
		return false
	}
	return !strings.ContainsAny(id, `/\`+"\x00")
}

func notFound(coll, id string) error {
	return fmt.Errorf("%w: %s %q", factory.ErrNotFound, strings.TrimSuffix(coll, "s"), id)
}

func (s *Store) putDoc(ctx context.Context, coll, id, projectID string, sortAt time.Time, v any) error {
	if id == "" {
		return fmt.Errorf("%w: %s record without id", factory.ErrValidation, coll)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ts := sortAt.UTC().UnixNano()
	if sortAt.IsZero() {
		ts = 0
	}
	var q string
	if s.dialect == DialectMySQL {
		q = fmt.Sprintf(
			`INSERT INTO %s (id, project_id, sort_at, data) VALUES (?, ?, ?, ?)
			 ON DUPLICATE KEY UPDATE project_id = VALUES(project_id), sort_at = VALUES(sort_at), data = VALUES(data)`,
			s.tbl(coll),
		)
	} else {
		q = fmt.Sprintf(
			`INSERT INTO %s (id, project_id, sort_at, data) VALUES (%s, %s, %s, %s)
			 ON CONFLICT (id) DO UPDATE SET project_id = EXCLUDED.project_id, sort_at = EXCLUDED.sort_at, data = EXCLUDED.data`,
			s.tbl(coll), s.ph(1), s.ph(2), s.ph(3), s.ph(4),
		)
	}
	if _, err := s.db.ExecContext(ctx, q, id, projectID, ts, string(raw)); err != nil {
		return fmt.Errorf("sqlstore put %s/%s: %w", coll, id, err)
	}
	return nil
}

func getDoc[T any](ctx context.Context, s *Store, coll, id string) (*T, error) {
	if !validID(id) {
		return nil, notFound(coll, id)
	}
	q := fmt.Sprintf(`SELECT data FROM %s WHERE id = %s`, s.tbl(coll), s.ph(1))
	var raw string
	err := s.db.QueryRowContext(ctx, q, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound(coll, id)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlstore get %s/%s: %w", coll, id, err)
	}
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("sqlstore decode %s/%s: %w", coll, id, err)
	}
	return &v, nil
}

func listDocs[T any](ctx context.Context, s *Store, coll, projectID string) ([]*T, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if projectID != "" {
		q := fmt.Sprintf(`SELECT data FROM %s WHERE project_id = %s ORDER BY sort_at ASC, id ASC`, s.tbl(coll), s.ph(1))
		rows, err = s.db.QueryContext(ctx, q, projectID)
	} else {
		q := fmt.Sprintf(`SELECT data FROM %s ORDER BY sort_at ASC, id ASC`, s.tbl(coll))
		rows, err = s.db.QueryContext(ctx, q)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlstore list %s: %w", coll, err)
	}
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			continue
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

func (s *Store) delDoc(ctx context.Context, coll, id string) error {
	if !validID(id) {
		return nil
	}
	q := fmt.Sprintf(`DELETE FROM %s WHERE id = %s`, s.tbl(coll), s.ph(1))
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

/* ───────────────────────── factory.Store ───────────────────────── */

func (s *Store) PutProject(ctx context.Context, p *factory.Project) error {
	return s.putDoc(ctx, "projects", p.ID, p.ID, p.CreatedAt, p)
}
func (s *Store) GetProject(ctx context.Context, id string) (*factory.Project, error) {
	return getDoc[factory.Project](ctx, s, "projects", id)
}
func (s *Store) ListProjects(ctx context.Context) ([]*factory.Project, error) {
	return listDocs[factory.Project](ctx, s, "projects", "")
}
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	return s.delDoc(ctx, "projects", id)
}

func (s *Store) PutWorkOrder(ctx context.Context, wo *factory.WorkOrder) error {
	return s.putDoc(ctx, "work_orders", wo.ID, wo.ProjectID, wo.CreatedAt, wo)
}
func (s *Store) GetWorkOrder(ctx context.Context, id string) (*factory.WorkOrder, error) {
	return getDoc[factory.WorkOrder](ctx, s, "work_orders", id)
}
func (s *Store) ListWorkOrders(ctx context.Context, projectID string) ([]*factory.WorkOrder, error) {
	return listDocs[factory.WorkOrder](ctx, s, "work_orders", projectID)
}
func (s *Store) DeleteWorkOrder(ctx context.Context, id string) error {
	return s.delDoc(ctx, "work_orders", id)
}

func (s *Store) PutMission(ctx context.Context, m *factory.Mission) error {
	return s.putDoc(ctx, "missions", m.ID, m.ProjectID, m.CreatedAt, m)
}
func (s *Store) GetMission(ctx context.Context, id string) (*factory.Mission, error) {
	return getDoc[factory.Mission](ctx, s, "missions", id)
}
func (s *Store) ListMissions(ctx context.Context) ([]*factory.Mission, error) {
	return listDocs[factory.Mission](ctx, s, "missions", "")
}

func (s *Store) PutReceipt(ctx context.Context, r *factory.Receipt) error {
	return s.putDoc(ctx, "receipts", r.ID, "", r.CreatedAt, r)
}
func (s *Store) GetReceipt(ctx context.Context, id string) (*factory.Receipt, error) {
	return getDoc[factory.Receipt](ctx, s, "receipts", id)
}

func (s *Store) PutApproval(ctx context.Context, a *factory.Approval) error {
	return s.putDoc(ctx, "approvals", a.ID, a.ProjectID, a.RequestedAt, a)
}
func (s *Store) GetApproval(ctx context.Context, id string) (*factory.Approval, error) {
	return getDoc[factory.Approval](ctx, s, "approvals", id)
}
func (s *Store) ListApprovals(ctx context.Context) ([]*factory.Approval, error) {
	return listDocs[factory.Approval](ctx, s, "approvals", "")
}

func (s *Store) NextSequence(ctx context.Context, name string) (int, error) {
	s.seqMu.Lock()
	defer s.seqMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var cur int
	selQ := fmt.Sprintf(`SELECT value FROM %s WHERE name = %s`, s.tbl("sequences"), s.ph(1))
	err = tx.QueryRowContext(ctx, selQ, name).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		cur = 1
		insQ := fmt.Sprintf(`INSERT INTO %s (name, value) VALUES (%s, %s)`, s.tbl("sequences"), s.ph(1), s.ph(2))
		if _, err := tx.ExecContext(ctx, insQ, name, cur); err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	} else {
		cur++
		updQ := fmt.Sprintf(`UPDATE %s SET value = %s WHERE name = %s`, s.tbl("sequences"), s.ph(1), s.ph(2))
		if _, err := tx.ExecContext(ctx, updQ, cur, name); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return cur, nil
}

/* ───────────────────────── factory.ExtendedStore ───────────────────────── */

func (s *Store) PutTriggerRule(ctx context.Context, r *factory.TriggerRule) error {
	return s.putDoc(ctx, "triggers", r.ID, r.ProjectID, r.CreatedAt, r)
}
func (s *Store) GetTriggerRule(ctx context.Context, id string) (*factory.TriggerRule, error) {
	return getDoc[factory.TriggerRule](ctx, s, "triggers", id)
}
func (s *Store) ListTriggerRules(ctx context.Context, projectID string) ([]*factory.TriggerRule, error) {
	return listDocs[factory.TriggerRule](ctx, s, "triggers", projectID)
}
func (s *Store) DeleteTriggerRule(ctx context.Context, id string) error {
	return s.delDoc(ctx, "triggers", id)
}

func (s *Store) PutRelease(ctx context.Context, rel *factory.Release) error {
	return s.putDoc(ctx, "releases", rel.ID, rel.ProjectID, rel.CreatedAt, rel)
}
func (s *Store) GetRelease(ctx context.Context, id string) (*factory.Release, error) {
	return getDoc[factory.Release](ctx, s, "releases", id)
}
func (s *Store) ListReleases(ctx context.Context, projectID string) ([]*factory.Release, error) {
	return listDocs[factory.Release](ctx, s, "releases", projectID)
}

func (s *Store) PutOptimization(ctx context.Context, p *factory.OptimizationProposal) error {
	return s.putDoc(ctx, "optimizations", p.ID, p.ProjectID, p.CreatedAt, p)
}
func (s *Store) GetOptimization(ctx context.Context, id string) (*factory.OptimizationProposal, error) {
	return getDoc[factory.OptimizationProposal](ctx, s, "optimizations", id)
}
func (s *Store) ListOptimizations(ctx context.Context, projectID string) ([]*factory.OptimizationProposal, error) {
	out, err := listDocs[factory.OptimizationProposal](ctx, s, "optimizations", projectID)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, err
}

func (s *Store) PutComprehensionDebt(ctx context.Context, projectID string, d *factory.ComprehensionDebt) error {
	return s.putDoc(ctx, "comprehension_debt", projectID, projectID, d.LastShippedAt, d)
}
func (s *Store) GetComprehensionDebt(ctx context.Context, projectID string) (*factory.ComprehensionDebt, error) {
	d, err := getDoc[factory.ComprehensionDebt](ctx, s, "comprehension_debt", projectID)
	if errors.Is(err, factory.ErrNotFound) {
		return &factory.ComprehensionDebt{}, nil
	}
	return d, err
}
