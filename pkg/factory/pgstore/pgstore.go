// Package pgstore is a PostgreSQL implementation of GoFlow Factory's
// factory.Store, on pgx v5.
//
// It stores, in the schema factory, the records the factory keeps: projects, work orders, missions, receipts,
// approvals and named sequences. Each record is a JSONB document in its own
// table, with the columns the store queries on (project id, sort time) and a
// version number. Migrations run on startup, in one transaction under an
// advisory lock, so several replicas can start at once.
//
// Semantics match the root's memory and file stores: Put overwrites, Get
// returns a fresh copy and an error wrapping factory.ErrNotFound for an unknown
// or malformed id, lists are ordered by creation time, NextSequence is atomic
// across processes. On top of that the store offers optimistic concurrency:
// every write bumps the record's version; Version reads it and PutIfVersion
// writes only at an expected version (else factory.ErrConflict: the If-Match
// of an API). UpdateWorkOrder, UpdateMission and UpdateApproval run a
// read-modify-write in one transaction under a row lock, so concurrent
// updates never lose each other.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nuulab/goflow/pkg/factory"
)

// Collection names a table.
type Collection string

const (
	Projects          Collection = "projects"
	WorkOrders        Collection = "work_orders"
	Missions          Collection = "missions"
	Receipts          Collection = "receipts"
	Approvals         Collection = "approvals"
	Triggers          Collection = "triggers"
	Releases          Collection = "releases"
	Optimizations     Collection = "optimizations"
	ComprehensionDebt Collection = "comprehension_debt"
)

// DefaultSchema is the schema the tables live in.
const DefaultSchema = "goflow_factory"

// Options configure a Store.
type Options struct {
	// Schema holds the tables (default DefaultSchema). Lower-case letters,
	// digits and underscores.
	Schema string
	// SkipMigrate does not run migrations on New (run Migrate yourself).
	SkipMigrate bool
}

// Store is a factory.Store on PostgreSQL.
type Store struct {
	pool   *pgxpool.Pool
	schema string
	owned  bool
}

var (
	_ factory.Store         = (*Store)(nil)
	_ factory.ExtendedStore = (*Store)(nil)
)

var schemaRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// New returns a Store on pool and runs the migrations (unless SkipMigrate).
func New(ctx context.Context, pool *pgxpool.Pool, opts Options) (*Store, error) {
	if pool == nil {
		return nil, errors.New("pgstore: nil pool")
	}
	if opts.Schema == "" {
		opts.Schema = DefaultSchema
	}
	if !schemaRe.MatchString(opts.Schema) {
		return nil, fmt.Errorf("pgstore: schema %q must match %s", opts.Schema, schemaRe)
	}
	s := &Store{pool: pool, schema: opts.Schema}
	if !opts.SkipMigrate {
		if err := s.Migrate(ctx); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Open connects to databaseURL and returns a Store that owns the pool
// (Close closes it).
func Open(ctx context.Context, databaseURL string, opts Options) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("pgstore: %w", err)
	}
	s, err := New(ctx, pool, opts)
	if err != nil {
		pool.Close()
		return nil, err
	}
	s.owned = true
	return s, nil
}

// Close closes the pool when the Store opened it.
func (s *Store) Close() {
	if s.owned {
		s.pool.Close()
	}
}

// Pool returns the underlying pool.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Schema returns the schema name.
func (s *Store) Schema() string { return s.schema }

func (s *Store) table(name string) string { return pgx.Identifier{s.schema, name}.Sanitize() }

/* ───────────────────────── migrations ───────────────────────── */

// migrations are applied in order; never edit a released one, append.
var migrations = []string{
	// 1: the record tables and sequences.
	`CREATE TABLE IF NOT EXISTS {{projects}} (
	   id text PRIMARY KEY, data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE TABLE IF NOT EXISTS {{work_orders}} (
	   id text PRIMARY KEY, project_id text NOT NULL DEFAULT '', data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE INDEX IF NOT EXISTS work_orders_project ON {{work_orders}} (project_id, sort_at, id);
	 CREATE TABLE IF NOT EXISTS {{missions}} (
	   id text PRIMARY KEY, data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE TABLE IF NOT EXISTS {{receipts}} (
	   id text PRIMARY KEY, data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE TABLE IF NOT EXISTS {{approvals}} (
	   id text PRIMARY KEY, data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE TABLE IF NOT EXISTS {{sequences}} (name text PRIMARY KEY, value bigint NOT NULL);`,
	// 2: lookups the factory makes often.
	`CREATE INDEX IF NOT EXISTS missions_work_order ON {{missions}} ((data->>'work_order_id'));
	 CREATE INDEX IF NOT EXISTS receipts_mission ON {{receipts}} ((data->>'mission_id'));
	 CREATE INDEX IF NOT EXISTS approvals_status ON {{approvals}} ((data->>'status'), sort_at);`,
	// 3: extended records for triggers, releases, self-improving optimizations, and dark comprehension debt.
	`CREATE TABLE IF NOT EXISTS {{triggers}} (
	   id text PRIMARY KEY, project_id text NOT NULL DEFAULT '', data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE INDEX IF NOT EXISTS triggers_project ON {{triggers}} (project_id, sort_at, id);
	 CREATE TABLE IF NOT EXISTS {{releases}} (
	   id text PRIMARY KEY, project_id text NOT NULL DEFAULT '', data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE INDEX IF NOT EXISTS releases_project ON {{releases}} (project_id, sort_at, id);
	 CREATE TABLE IF NOT EXISTS {{optimizations}} (
	   id text PRIMARY KEY, project_id text NOT NULL DEFAULT '', data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
	 CREATE INDEX IF NOT EXISTS optimizations_project ON {{optimizations}} (project_id, sort_at, id);
	 CREATE TABLE IF NOT EXISTS {{comprehension_debt}} (
	   id text PRIMARY KEY, data jsonb NOT NULL, version bigint NOT NULL DEFAULT 1,
	   sort_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());`,
}

var placeholder = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

// render replaces {{table}} with the schema-qualified, quoted table name.
func (s *Store) render(sql string) string {
	return placeholder.ReplaceAllStringFunc(sql, func(m string) string {
		return s.table(strings.Trim(m, "{}"))
	})
}

// Migrate creates the schema and applies pending migrations in one
// transaction under an advisory lock keyed by the schema name.
func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore migrate: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "goflow-pgstore:"+s.schema); err != nil {
		return fmt.Errorf("pgstore migrate lock: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS `+pgx.Identifier{s.schema}.Sanitize()); err != nil {
		return fmt.Errorf("pgstore migrate schema: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS `+s.table("schema_migrations")+
		` (version int PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("pgstore migrate: %w", err)
	}
	var current int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM `+s.table("schema_migrations")).Scan(&current); err != nil {
		return fmt.Errorf("pgstore migrate: %w", err)
	}
	for v := current + 1; v <= len(migrations); v++ {
		if _, err := tx.Exec(ctx, s.render(migrations[v-1])); err != nil {
			return fmt.Errorf("pgstore migration %d: %w", v, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO `+s.table("schema_migrations")+` (version) VALUES ($1)`, v); err != nil {
			return fmt.Errorf("pgstore migration %d: %w", v, err)
		}
	}
	return tx.Commit(ctx)
}

// SchemaVersion returns the newest applied migration.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.pool.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM `+s.table("schema_migrations")).Scan(&v)
	return v, err
}

/* ───────────────────────── documents ───────────────────────── */

// validID mirrors the root store: ids are generated by the factory; anything
// with a path separator, a leading dot or over 128 bytes is not one.
func validID(id string) bool {
	if id == "" || len(id) > 128 || strings.HasPrefix(id, ".") {
		return false
	}
	return !strings.ContainsAny(id, `/\`+"\x00")
}

func notFound(coll Collection, id string) error {
	return fmt.Errorf("%w: %s %q", factory.ErrNotFound, strings.TrimSuffix(string(coll), "s"), id)
}

type row struct {
	id, projectID string
	sortAt        time.Time
	data          []byte
}

func sortTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Unix(0, 0).UTC()
	}
	return t
}

func (s *Store) put(ctx context.Context, coll Collection, r row) error {
	if r.id == "" {
		return fmt.Errorf("%w: %s record without id", factory.ErrValidation, coll)
	}
	var err error
	if coll == WorkOrders || coll == Triggers || coll == Releases || coll == Optimizations {
		_, err = s.pool.Exec(ctx, `INSERT INTO `+s.table(string(coll))+` (id, project_id, data, sort_at) VALUES ($1, $2, $3, $4)
		  ON CONFLICT (id) DO UPDATE SET project_id = EXCLUDED.project_id, data = EXCLUDED.data, sort_at = EXCLUDED.sort_at,
		  version = `+s.table(string(coll))+`.version + 1, updated_at = now()`, r.id, r.projectID, r.data, sortTime(r.sortAt))
	} else {
		_, err = s.pool.Exec(ctx, `INSERT INTO `+s.table(string(coll))+` (id, data, sort_at) VALUES ($1, $2, $3)
		  ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, sort_at = EXCLUDED.sort_at,
		  version = `+s.table(string(coll))+`.version + 1, updated_at = now()`, r.id, r.data, sortTime(r.sortAt))
	}
	if err != nil {
		return fmt.Errorf("pgstore put %s/%s: %w", coll, r.id, err)
	}
	return nil
}

func getDoc[T any](ctx context.Context, s *Store, coll Collection, id string) (*T, error) {
	if !validID(id) {
		return nil, notFound(coll, id)
	}
	var data []byte
	err := s.pool.QueryRow(ctx, `SELECT data FROM `+s.table(string(coll))+` WHERE id = $1`, id).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound(coll, id)
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore get %s/%s: %w", coll, id, err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("pgstore decode %s/%s: %w", coll, id, err)
	}
	return &v, nil
}

func listDocs[T any](ctx context.Context, s *Store, coll Collection, where string, args ...any) ([]*T, error) {
	rows, err := s.pool.Query(ctx, `SELECT data FROM `+s.table(string(coll))+` `+where+` ORDER BY sort_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore list %s: %w", coll, err)
	}
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var v T
		if json.Unmarshal(data, &v) != nil {
			continue // a corrupt row is skipped, not fatal (as the file store)
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

func (s *Store) del(ctx context.Context, coll Collection, id string) error {
	if !validID(id) {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM `+s.table(string(coll))+` WHERE id = $1`, id); err != nil {
		return fmt.Errorf("pgstore delete %s/%s: %w", coll, id, err)
	}
	return nil
}

func marshalRow(id, projectID string, sortAt time.Time, v any) (row, error) {
	data, err := json.Marshal(v)
	return row{id: id, projectID: projectID, sortAt: sortAt, data: data}, err
}

/* ───────────────────────── factory.Store ───────────────────────── */

func (s *Store) PutProject(ctx context.Context, p *factory.Project) error {
	r, err := marshalRow(p.ID, "", p.CreatedAt, p)
	if err != nil {
		return err
	}
	return s.put(ctx, Projects, r)
}

func (s *Store) GetProject(ctx context.Context, id string) (*factory.Project, error) {
	return getDoc[factory.Project](ctx, s, Projects, id)
}

func (s *Store) ListProjects(ctx context.Context) ([]*factory.Project, error) {
	return listDocs[factory.Project](ctx, s, Projects, "")
}

func (s *Store) DeleteProject(ctx context.Context, id string) error { return s.del(ctx, Projects, id) }

func (s *Store) PutWorkOrder(ctx context.Context, wo *factory.WorkOrder) error {
	r, err := marshalRow(wo.ID, wo.ProjectID, wo.CreatedAt, wo)
	if err != nil {
		return err
	}
	return s.put(ctx, WorkOrders, r)
}

func (s *Store) GetWorkOrder(ctx context.Context, id string) (*factory.WorkOrder, error) {
	return getDoc[factory.WorkOrder](ctx, s, WorkOrders, id)
}

func (s *Store) ListWorkOrders(ctx context.Context, projectID string) ([]*factory.WorkOrder, error) {
	if projectID == "" {
		return listDocs[factory.WorkOrder](ctx, s, WorkOrders, "")
	}
	return listDocs[factory.WorkOrder](ctx, s, WorkOrders, "WHERE project_id = $1", projectID)
}

func (s *Store) DeleteWorkOrder(ctx context.Context, id string) error {
	return s.del(ctx, WorkOrders, id)
}

func (s *Store) PutMission(ctx context.Context, m *factory.Mission) error {
	r, err := marshalRow(m.ID, "", m.CreatedAt, m)
	if err != nil {
		return err
	}
	return s.put(ctx, Missions, r)
}

func (s *Store) GetMission(ctx context.Context, id string) (*factory.Mission, error) {
	return getDoc[factory.Mission](ctx, s, Missions, id)
}

func (s *Store) ListMissions(ctx context.Context) ([]*factory.Mission, error) {
	return listDocs[factory.Mission](ctx, s, Missions, "")
}

func (s *Store) PutReceipt(ctx context.Context, rc *factory.Receipt) error {
	r, err := marshalRow(rc.ID, "", rc.CreatedAt, rc)
	if err != nil {
		return err
	}
	return s.put(ctx, Receipts, r)
}

func (s *Store) GetReceipt(ctx context.Context, id string) (*factory.Receipt, error) {
	return getDoc[factory.Receipt](ctx, s, Receipts, id)
}

func (s *Store) PutApproval(ctx context.Context, a *factory.Approval) error {
	r, err := marshalRow(a.ID, "", a.RequestedAt, a)
	if err != nil {
		return err
	}
	return s.put(ctx, Approvals, r)
}

func (s *Store) GetApproval(ctx context.Context, id string) (*factory.Approval, error) {
	return getDoc[factory.Approval](ctx, s, Approvals, id)
}

func (s *Store) ListApprovals(ctx context.Context) ([]*factory.Approval, error) {
	return listDocs[factory.Approval](ctx, s, Approvals, "")
}

// NextSequence increments the named counter in one statement (atomic across
// processes and replicas).
func (s *Store) NextSequence(ctx context.Context, name string) (int, error) {
	var v int64
	err := s.pool.QueryRow(ctx, `INSERT INTO `+s.table("sequences")+` (name, value) VALUES ($1, 1)
	  ON CONFLICT (name) DO UPDATE SET value = `+s.table("sequences")+`.value + 1 RETURNING value`, name).Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("pgstore sequence %s: %w", name, err)
	}
	return int(v), nil
}

/* ───────────────────────── optimistic concurrency ───────────────────────── */

// Version returns a record's version (1 after the first write, +1 per write).
func (s *Store) Version(ctx context.Context, coll Collection, id string) (int64, error) {
	if !validID(id) {
		return 0, notFound(coll, id)
	}
	var v int64
	err := s.pool.QueryRow(ctx, `SELECT version FROM `+s.table(string(coll))+` WHERE id = $1`, id).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, notFound(coll, id)
	}
	return v, err
}

func rowFor(coll Collection, v any) (row, error) {
	switch r := v.(type) {
	case *factory.Project:
		return marshalRow(r.ID, "", r.CreatedAt, r)
	case *factory.WorkOrder:
		return marshalRow(r.ID, r.ProjectID, r.CreatedAt, r)
	case *factory.Mission:
		return marshalRow(r.ID, "", r.CreatedAt, r)
	case *factory.Receipt:
		return marshalRow(r.ID, "", r.CreatedAt, r)
	case *factory.Approval:
		return marshalRow(r.ID, "", r.RequestedAt, r)
	}
	return row{}, fmt.Errorf("%w: pgstore cannot store %T in %s", factory.ErrValidation, v, coll)
}

// PutIfVersion writes record v (a *factory.Project, *WorkOrder, *Mission,
// *Receipt or *Approval) only if its stored version is expected; expected 0
// means "must not exist yet". It returns the new version, or an error
// wrapping factory.ErrConflict.
func (s *Store) PutIfVersion(ctx context.Context, coll Collection, v any, expected int64) (int64, error) {
	r, err := rowFor(coll, v)
	if err != nil {
		return 0, err
	}
	if r.id == "" {
		return 0, fmt.Errorf("%w: %s record without id", factory.ErrValidation, coll)
	}
	return s.casWrite(ctx, s.pool, coll, r, expected)
}

type execer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Store) casWrite(ctx context.Context, q execer, coll Collection, r row, expected int64) (int64, error) {
	var (
		v   int64
		err error
	)
	t := s.table(string(coll))
	switch {
	case expected == 0 && coll == WorkOrders:
		err = q.QueryRow(ctx, `INSERT INTO `+t+` (id, project_id, data, sort_at) VALUES ($1, $2, $3, $4)
		  ON CONFLICT (id) DO NOTHING RETURNING version`, r.id, r.projectID, r.data, sortTime(r.sortAt)).Scan(&v)
	case expected == 0:
		err = q.QueryRow(ctx, `INSERT INTO `+t+` (id, data, sort_at) VALUES ($1, $2, $3)
		  ON CONFLICT (id) DO NOTHING RETURNING version`, r.id, r.data, sortTime(r.sortAt)).Scan(&v)
	default:
		set := `data = $2, sort_at = $3`
		args := []any{r.id, r.data, sortTime(r.sortAt), expected}
		if coll == WorkOrders {
			set += `, project_id = $5`
			args = append(args, r.projectID)
		}
		err = q.QueryRow(ctx, `UPDATE `+t+` SET `+set+`, version = version + 1, updated_at = now()
		  WHERE id = $1 AND version = $4 RETURNING version`, args...).Scan(&v)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: %s %q changed (expected version %d)", factory.ErrConflict, strings.TrimSuffix(string(coll), "s"), r.id, expected)
	}
	if err != nil {
		return 0, fmt.Errorf("pgstore write %s/%s: %w", coll, r.id, err)
	}
	return v, nil
}

func update[T any](ctx context.Context, s *Store, coll Collection, id string, fn func(*T) error) (*T, error) {
	if !validID(id) {
		return nil, notFound(coll, id)
	}
	var out *T
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			data    []byte
			version int64
		)
		// The row lock serializes read-modify-writes of one record, so none is
		// lost and none livelocks; plain Puts wait for the commit.
		err := tx.QueryRow(ctx, `SELECT data, version FROM `+s.table(string(coll))+` WHERE id = $1 FOR UPDATE`, id).Scan(&data, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound(coll, id)
		}
		if err != nil {
			return err
		}
		var v T
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("pgstore decode %s/%s: %w", coll, id, err)
		}
		if err := fn(&v); err != nil {
			return err
		}
		r, err := rowFor(coll, &v)
		if err != nil {
			return err
		}
		if r.id != id {
			return fmt.Errorf("%w: update may not change the id", factory.ErrValidation)
		}
		if _, err := s.casWrite(ctx, tx, coll, r, version); err != nil {
			return err
		}
		out = &v
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateWorkOrder reads a work order under a row lock, applies fn and writes
// it back with a version check, in one transaction: concurrent updates of
// the same record apply one after another and none is lost. An error from fn
// rolls back and is returned as is.
func (s *Store) UpdateWorkOrder(ctx context.Context, id string, fn func(*factory.WorkOrder) error) (*factory.WorkOrder, error) {
	return update(ctx, s, WorkOrders, id, fn)
}

// UpdateMission is UpdateWorkOrder for missions.
func (s *Store) UpdateMission(ctx context.Context, id string, fn func(*factory.Mission) error) (*factory.Mission, error) {
	return update(ctx, s, Missions, id, fn)
}

// UpdateApproval is UpdateWorkOrder for approvals (deciding an approval
// exactly once).
func (s *Store) UpdateApproval(ctx context.Context, id string, fn func(*factory.Approval) error) (*factory.Approval, error) {
	return update(ctx, s, Approvals, id, fn)
}

// Tx runs fn in one transaction (for callers that write several records
// atomically with their own SQL against Pool's tables).
func (s *Store) Tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, fn)
}

/* ───────────────────────── factory.ExtendedStore ───────────────────────── */

func (s *Store) PutTriggerRule(ctx context.Context, r *factory.TriggerRule) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.put(ctx, Triggers, row{id: r.ID, projectID: r.ProjectID, sortAt: r.CreatedAt, data: data})
}

func (s *Store) GetTriggerRule(ctx context.Context, id string) (*factory.TriggerRule, error) {
	return getDoc[factory.TriggerRule](ctx, s, Triggers, id)
}

func (s *Store) ListTriggerRules(ctx context.Context, projectID string) ([]*factory.TriggerRule, error) {
	return listDocs[factory.TriggerRule](ctx, s, Triggers, projectID)
}

func (s *Store) DeleteTriggerRule(ctx context.Context, id string) error {
	if !validID(id) {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM `+s.table(string(Triggers))+` WHERE id = $1`, id)
	return err
}

func (s *Store) PutRelease(ctx context.Context, rel *factory.Release) error {
	data, err := json.Marshal(rel)
	if err != nil {
		return err
	}
	return s.put(ctx, Releases, row{id: rel.ID, projectID: rel.ProjectID, sortAt: rel.CreatedAt, data: data})
}

func (s *Store) GetRelease(ctx context.Context, id string) (*factory.Release, error) {
	return getDoc[factory.Release](ctx, s, Releases, id)
}

func (s *Store) ListReleases(ctx context.Context, projectID string) ([]*factory.Release, error) {
	return listDocs[factory.Release](ctx, s, Releases, projectID)
}

func (s *Store) PutOptimization(ctx context.Context, p *factory.OptimizationProposal) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.put(ctx, Optimizations, row{id: p.ID, projectID: p.ProjectID, sortAt: p.CreatedAt, data: data})
}

func (s *Store) GetOptimization(ctx context.Context, id string) (*factory.OptimizationProposal, error) {
	return getDoc[factory.OptimizationProposal](ctx, s, Optimizations, id)
}

func (s *Store) ListOptimizations(ctx context.Context, projectID string) ([]*factory.OptimizationProposal, error) {
	return listDocs[factory.OptimizationProposal](ctx, s, Optimizations, projectID)
}

func (s *Store) PutComprehensionDebt(ctx context.Context, projectID string, d *factory.ComprehensionDebt) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.put(ctx, ComprehensionDebt, row{id: projectID, sortAt: d.LastShippedAt, data: data})
}

func (s *Store) GetComprehensionDebt(ctx context.Context, projectID string) (*factory.ComprehensionDebt, error) {
	d, err := getDoc[factory.ComprehensionDebt](ctx, s, ComprehensionDebt, projectID)
	if errors.Is(err, factory.ErrNotFound) {
		return &factory.ComprehensionDebt{}, nil
	}
	return d, err
}
