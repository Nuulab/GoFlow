package factory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/connect"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/workflow"
)

// Config configures a Factory. Only Store is effectively required; every
// other field has a default.
type Config struct {
	// Store persists records (default: NewMemoryStore()).
	Store Store
	// Engine runs missions as durable workflows (default: a new engine
	// without persistence). Use one Factory per Engine: the factory registers
	// the workflows "factory.mission" and "factory.mission.merge".
	Engine *workflow.Engine
	// Gateway serves the agents' models; nil allows simulated projects only.
	Gateway *gateway.Gateway
	// Model is the default model spec for projects that name none
	// ("" = the gateway's default).
	Model string
	// WorkspaceRoot holds one worktree (or clone) per mission
	// (default .goflow/factory/workspaces).
	WorkspaceRoot string
	// KeyPath is the receipt signing key (default .goflow/factory/receipt.ed25519),
	// created on first use.
	KeyPath string
	// GitHubToken authenticates GitHub calls (default: $GITHUB_TOKEN). When
	// Connect and GitHubConnector are set, a token is requested from the
	// connector instead.
	GitHubToken     string
	Connect         *connect.Manager
	GitHubConnector string
	// GitHubAPIURL and GitHubGitURL default to api.github.com and github.com.
	GitHubAPIURL string
	GitHubGitURL string
	// RetryLimit is the number of counted failures before a mission is
	// blocked with qa_retries_exhausted (default 3).
	RetryLimit int
	// StageAttempts is how many times a stage that errors (not a failed
	// check: a crash, a provider error, an unreadable result) is run before
	// the mission is blocked (default 2).
	StageAttempts int
	// MaxAgentSteps bounds each agent's tool loop (default 40).
	MaxAgentSteps int
	// StageTimeout bounds one run of a stage, retries included (default 30 minutes).
	StageTimeout time.Duration
	// Logger (default slog.Default()).
	Logger *slog.Logger
}

// Factory runs the mission loop. Create it with New, then Start it.
type Factory struct {
	cfg    Config
	store  Store
	ext    ExtendedStore
	engine *workflow.Engine
	signer *Signer
	bus    *Bus
	log    *slog.Logger
	gh     *GitHubClient

	sim      *SimLLM
	simGW    *gateway.Gateway
	simModel core.LLM

	mu      sync.Mutex // serializes read-modify-write of records
	mergeMu sync.Mutex // serializes git merges onto shared target branches (main / release/*)

	triggerMu   sync.Mutex
	triggerLast map[string]time.Time

	runsMu sync.Mutex
	runs   map[string]*missionRun

	baseCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	lifeMu  sync.Mutex
	started bool
	closed  bool
}

type missionRun struct {
	runID  string
	cancel context.CancelFunc
	done   chan struct{}
}

// New creates a Factory: it loads (or creates) the receipt key and registers
// the mission workflows on the engine.
func New(cfg Config) (*Factory, error) {
	if cfg.Store == nil {
		cfg.Store = NewMemoryStore()
	}
	if cfg.Engine == nil {
		cfg.Engine = workflow.NewEngine(nil)
	}
	if cfg.WorkspaceRoot == "" {
		cfg.WorkspaceRoot = filepath.Join(".goflow", "factory", "workspaces")
	}
	if cfg.KeyPath == "" {
		cfg.KeyPath = DefaultKeyPath
	}
	if cfg.GitHubToken == "" && cfg.Connect == nil {
		cfg.GitHubToken = os.Getenv("GITHUB_TOKEN")
	}
	if cfg.GitHubAPIURL == "" {
		cfg.GitHubAPIURL = DefaultGitHubAPIURL
	}
	if cfg.GitHubGitURL == "" {
		cfg.GitHubGitURL = DefaultGitHubGitURL
	}
	if cfg.RetryLimit <= 0 {
		cfg.RetryLimit = 3
	}
	if cfg.StageAttempts <= 0 {
		cfg.StageAttempts = 2
	}
	if cfg.MaxAgentSteps <= 0 {
		cfg.MaxAgentSteps = 40
	}
	if cfg.StageTimeout <= 0 {
		cfg.StageTimeout = 30 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	root, err := filepath.Abs(cfg.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	cfg.WorkspaceRoot = root
	signer, err := LoadOrCreateSigner(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	extStore, ok := cfg.Store.(ExtendedStore)
	if !ok {
		extStore = newMemoryExtendedStore()
	}
	f := &Factory{
		cfg:         cfg,
		store:       cfg.Store,
		ext:         extStore,
		engine:      cfg.Engine,
		signer:      signer,
		bus:         NewBus(),
		log:         cfg.Logger.With("component", "factory"),
		runs:        map[string]*missionRun{},
		triggerLast: map[string]time.Time{},
		sim:         &SimLLM{},
	}
	f.simGW, f.simModel = newSimGateway(f.sim)
	f.gh = &GitHubClient{BaseURL: cfg.GitHubAPIURL, Token: f.githubToken}
	f.baseCtx, f.cancel = context.WithCancel(context.Background())
	f.registerWorkflows()
	return f, nil
}

func (f *Factory) githubToken(ctx context.Context) (string, error) {
	if f.cfg.Connect != nil && f.cfg.GitHubConnector != "" {
		resp, err := f.cfg.Connect.GetToken(ctx, f.cfg.GitHubConnector, connect.TokenRequest{Subject: connect.Subject{Type: "app", ID: "goflow-factory"}})
		if err != nil {
			return "", err
		}
		return resp.Token, nil
	}
	return f.cfg.GitHubToken, nil
}

// Start reconciles missions left running by a previous process: a mission
// that was planning, building or merging when the process stopped is
// blocked with worker_restarted (a person retries it); a mission awaiting
// its t3 review keeps waiting, and its approval is honoured.
func (f *Factory) Start(ctx context.Context) error {
	f.lifeMu.Lock()
	if f.closed {
		f.lifeMu.Unlock()
		return errors.New("factory: closed")
	}
	if f.started {
		f.lifeMu.Unlock()
		return nil
	}
	f.started = true
	f.lifeMu.Unlock()
	ms, err := f.store.ListMissions(ctx)
	if err != nil {
		return err
	}
	for _, m := range ms {
		switch m.Status {
		case MissionDraft, MissionPlanning, MissionInProgress, MissionMergeQueued:
			if f.liveRun(m.ID) != nil {
				continue
			}
			_, _ = f.blockMission(ctx, m.ID, "worker_restarted: the factory stopped while this mission ran; retry it")
		}
	}
	return nil
}

// Close stops every running mission (each is blocked with worker_stopped,
// except missions awaiting a t3 review, which keep waiting) and waits for
// them to wind down. Subscribers' channels are closed.
func (f *Factory) Close() error {
	f.lifeMu.Lock()
	if f.closed {
		f.lifeMu.Unlock()
		return nil
	}
	f.closed = true
	f.lifeMu.Unlock()
	f.cancel()
	f.wg.Wait()
	f.bus.closeAll()
	return nil
}

func (f *Factory) isClosed() bool {
	f.lifeMu.Lock()
	defer f.lifeMu.Unlock()
	return f.closed
}

// Subscribe returns a channel of events matching filter, and a function to
// unsubscribe. Events are dropped for a subscriber more than 256 behind.
func (f *Factory) Subscribe(filter EventFilter) (<-chan Event, func()) {
	return f.bus.Subscribe(filter, 256)
}

// Engine returns the workflow engine missions run on.
func (f *Factory) Engine() *workflow.Engine { return f.engine }

// Signer returns the receipt signer.
func (f *Factory) Signer() *Signer { return f.signer }

// SimulatedModel returns the scripted model used by simulated projects.
func (f *Factory) SimulatedModel() *SimLLM { return f.sim }

func (f *Factory) now() time.Time { return time.Now().UTC() }

func (f *Factory) emit(typ, projectID, workOrderID, missionID string, data any) {
	// Subscribers get their own copy: records keep changing after an event.
	switch v := data.(type) {
	case *Project:
		data = cloneJSON(v)
	case *WorkOrder:
		data = cloneJSON(v)
	case *Mission:
		data = cloneJSON(v)
	case *Receipt:
		data = cloneJSON(v)
	case *Approval:
		data = cloneJSON(v)
	case *MergeDecision:
		data = cloneJSON(v)
	}
	f.bus.Publish(Event{Type: typ, At: f.now(), ProjectID: projectID, WorkOrderID: workOrderID, MissionID: missionID, Data: data})
}

func cloneJSON[T any](v *T) *T {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return &out
}

/* ───────────────────────── ids ───────────────────────── */

// newID returns a UUIDv7 (time-ordered) string.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	ms := uint64(time.Now().UnixMilli())
	b[0], b[1], b[2], b[3], b[4], b[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

/* ───────────────────────── projects ───────────────────────── */

// ProjectInput creates a project.
type ProjectInput struct {
	Key         string           `json:"key"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Repo        Repo             `json:"repo"`
	Settings    *ProjectSettings `json:"settings"`
}

// SettingsPatch changes some project settings.
type SettingsPatch struct {
	Checks              *[]Check               `json:"checks"`
	AutoMergeTiers      *[]RiskTier            `json:"auto_merge_tiers"`
	ShellAllow          *[]string              `json:"shell_allow"`
	Model               *string                `json:"model"`
	Simulated           *bool                  `json:"simulated"`
	ExecutionMode       *ExecutionMode         `json:"execution_mode"`
	DeliveryMode        *DeliveryMode          `json:"delivery_mode"`
	Harness             *HarnessConfig         `json:"harness"`
	Loop                *LoopConfig            `json:"loop"`
	Swarm               *SwarmConfig           `json:"swarm"`
	Foreman             *ForemanConfig         `json:"foreman"`
	Fleet               *FleetPolicy           `json:"fleet"`
	Dark                *DarkPolicy            `json:"dark"`
	SelfImprovement     *SelfImprovementConfig `json:"self_improvement"`
	RolePromptOverrides *map[Role]string       `json:"role_prompt_overrides"`
}

// ProjectPatch changes a project. The key never changes.
type ProjectPatch struct {
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Repo        *Repo          `json:"repo"`
	Settings    *SettingsPatch `json:"settings"`
}

var reProjectKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

func (f *Factory) validateRepo(ctx context.Context, r *Repo) error {
	if r.DefaultBranch == "" {
		r.DefaultBranch = "main"
	}
	if strings.ContainsAny(r.DefaultBranch, " ~^:?*[\\") || strings.HasPrefix(r.DefaultBranch, "-") {
		return errorf(ErrValidation, "default_branch %q is not a valid branch name", r.DefaultBranch)
	}
	switch r.Provider {
	case ProviderGitHub:
		valid := regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
		if !valid.MatchString(r.Owner) || !valid.MatchString(r.Name) {
			return errorf(ErrValidation, "a github repo needs owner and name")
		}
		r.Path = ""
	case ProviderLocal:
		if r.Path == "" {
			return errorf(ErrValidation, "a local repo needs path")
		}
		abs, err := filepath.Abs(r.Path)
		if err != nil {
			return errorf(ErrValidation, "repo path: %v", err)
		}
		r.Path = abs
		if !isGitRepo(ctx, abs) {
			return errorf(ErrValidation, "%s is not a git repository", abs)
		}
		r.Owner, r.Name = "", filepath.Base(abs)
	default:
		return errorf(ErrValidation, "repo.provider must be github or local")
	}
	return nil
}

func validateSettings(s *ProjectSettings) error {
	if s.AutoMergeTiers == nil {
		s.AutoMergeTiers = append([]RiskTier(nil), DefaultAutoMergeTiers...)
	}
	for _, t := range s.AutoMergeTiers {
		if !t.Valid() {
			return errorf(ErrValidation, "auto_merge_tiers: %q is not a tier", t)
		}
		if t == TierT3 {
			return errorf(ErrValidation, "auto_merge_tiers may not include t3: t3 work always needs one person's review")
		}
	}
	if s.Checks == nil {
		s.Checks = []Check{}
	}
	seen := map[string]bool{}
	for i := range s.Checks {
		c := &s.Checks[i]
		c.Name, c.Command = strings.TrimSpace(c.Name), strings.TrimSpace(c.Command)
		if c.Name == "" || c.Command == "" {
			return errorf(ErrValidation, "every check needs a name and a command")
		}
		if seen[c.Name] {
			return errorf(ErrValidation, "duplicate check name %q", c.Name)
		}
		seen[c.Name] = true
		if c.TimeoutSeconds < 0 {
			return errorf(ErrValidation, "check %q: timeout_seconds must be positive", c.Name)
		}
	}
	if s.ShellAllow == nil {
		s.ShellAllow = []string{}
	}
	for _, c := range s.ShellAllow {
		if c == "" || strings.ContainsAny(c, `/\ `) {
			return errorf(ErrValidation, "shell_allow entries are executable names, got %q", c)
		}
	}
	if !s.ExecutionMode.Valid() {
		return errorf(ErrValidation, "execution_mode must be pipeline, loop, swarm, or foreman, got %q", s.ExecutionMode)
	}
	if !s.DeliveryMode.Valid() {
		return errorf(ErrValidation, "delivery_mode must be tiered, pr, release, fleet, or dark, got %q", s.DeliveryMode)
	}
	if s.Fleet != nil && s.Fleet.MaxTier != "" && !s.Fleet.MaxTier.Valid() {
		return errorf(ErrValidation, "fleet.max_tier %q is not a tier", s.Fleet.MaxTier)
	}
	return nil
}

// CreateProject creates a project.
func (f *Factory) CreateProject(ctx context.Context, in ProjectInput) (*Project, error) {
	in.Key = strings.ToUpper(strings.TrimSpace(in.Key))
	if !reProjectKey.MatchString(in.Key) {
		return nil, errorf(ErrValidation, "key must be 2–10 capital letters or digits, starting with a letter (e.g. GF)")
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.Key
	}
	if err := f.validateRepo(ctx, &in.Repo); err != nil {
		return nil, err
	}
	settings := ProjectSettings{}
	if in.Settings != nil {
		settings = *in.Settings
	}
	if err := validateSettings(&settings); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if p.Key == in.Key {
			return nil, errorf(ErrConflict, "project key %s is taken", in.Key)
		}
	}
	now := f.now()
	p := &Project{ID: newID(), Key: in.Key, Name: strings.TrimSpace(in.Name), Description: in.Description,
		Repo: in.Repo, Settings: settings, CreatedAt: now, UpdatedAt: now}
	if err := f.store.PutProject(ctx, p); err != nil {
		return nil, err
	}
	f.emit(EventProjectCreated, p.ID, "", "", p)
	return p, nil
}

// GetProject returns a project.
func (f *Factory) GetProject(ctx context.Context, id string) (*Project, error) {
	return f.store.GetProject(ctx, id)
}

// ListProjects lists projects, oldest first.
func (f *Factory) ListProjects(ctx context.Context) ([]*Project, error) {
	return f.store.ListProjects(ctx)
}

// UpdateProject changes a project. The repository can change only while no
// mission of the project is active.
func (f *Factory) UpdateProject(ctx context.Context, id string, patch ProjectPatch) (*Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.store.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	if patch.Name != nil {
		if strings.TrimSpace(*patch.Name) == "" {
			return nil, errorf(ErrValidation, "name may not be empty")
		}
		p.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Description != nil {
		p.Description = *patch.Description
	}
	if patch.Repo != nil {
		active, err := f.activeMissions(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if active > 0 {
			return nil, errorf(ErrConflict, "the repository cannot change while %d mission(s) are active", active)
		}
		r := *patch.Repo
		if err := f.validateRepo(ctx, &r); err != nil {
			return nil, err
		}
		p.Repo = r
	}
	if sp := patch.Settings; sp != nil {
		s := p.Settings
		if sp.Checks != nil {
			s.Checks = *sp.Checks
		}
		if sp.AutoMergeTiers != nil {
			s.AutoMergeTiers = *sp.AutoMergeTiers
		}
		if sp.ShellAllow != nil {
			s.ShellAllow = *sp.ShellAllow
		}
		if sp.Model != nil {
			s.Model = *sp.Model
		}
		if sp.Simulated != nil {
			s.Simulated = *sp.Simulated
		}
		if sp.ExecutionMode != nil {
			s.ExecutionMode = *sp.ExecutionMode
		}
		if sp.DeliveryMode != nil {
			s.DeliveryMode = *sp.DeliveryMode
		}
		if sp.Harness != nil {
			s.Harness = sp.Harness
		}
		if sp.Loop != nil {
			s.Loop = sp.Loop
		}
		if sp.Swarm != nil {
			s.Swarm = sp.Swarm
		}
		if sp.Foreman != nil {
			s.Foreman = sp.Foreman
		}
		if sp.Fleet != nil {
			s.Fleet = sp.Fleet
		}
		if sp.Dark != nil {
			s.Dark = sp.Dark
		}
		if sp.SelfImprovement != nil {
			s.SelfImprovement = sp.SelfImprovement
		}
		if sp.RolePromptOverrides != nil {
			s.RolePromptOverrides = *sp.RolePromptOverrides
		}
		if err := validateSettings(&s); err != nil {
			return nil, err
		}
		p.Settings = s
	}
	p.UpdatedAt = f.now()
	if err := f.store.PutProject(ctx, p); err != nil {
		return nil, err
	}
	f.emit(EventProjectUpdated, p.ID, "", "", p)
	return p, nil
}

// DeleteProject deletes a project and its work orders. It is refused while a
// mission of the project is active. Missions, receipts and approvals are
// kept as the audit record.
func (f *Factory) DeleteProject(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	active, err := f.activeMissions(ctx, p.ID)
	if err != nil {
		return err
	}
	if active > 0 {
		return errorf(ErrConflict, "%d mission(s) of %s are active; cancel them first", active, p.Key)
	}
	wos, err := f.store.ListWorkOrders(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, wo := range wos {
		if err := f.store.DeleteWorkOrder(ctx, wo.ID); err != nil {
			return err
		}
	}
	if err := f.store.DeleteProject(ctx, p.ID); err != nil {
		return err
	}
	f.emit(EventProjectDeleted, p.ID, "", "", map[string]string{"id": p.ID, "key": p.Key})
	return nil
}

// activeMissions counts a project's missions that are not merged, cancelled
// or blocked, plus blocked ones (they still hold a workspace). Caller holds f.mu.
func (f *Factory) activeMissions(ctx context.Context, projectID string) (int, error) {
	ms, err := f.store.ListMissions(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range ms {
		if m.ProjectID == projectID && !m.Status.Terminal() {
			n++
		}
	}
	return n, nil
}

/* ───────────────────────── work orders ───────────────────────── */

// WorkOrderInput creates a work order.
type WorkOrderInput struct {
	Title              string          `json:"title"`
	Description        string          `json:"description"`
	AcceptanceCriteria []string        `json:"acceptance_criteria"`
	RiskTier           RiskTier        `json:"risk_tier"`
	Priority           Priority        `json:"priority"`
	Labels             []string        `json:"labels"`
	Status             WorkOrderStatus `json:"status"`
	Assignee           *Assignee       `json:"assignee"`
	ExecutionMode      ExecutionMode   `json:"execution_mode,omitempty"`
	ReleaseID          string          `json:"release_id,omitempty"`
	TriggerID          string          `json:"trigger_id,omitempty"`
	CreatedBy          string          `json:"created_by"`
}

// WorkOrderPatch changes a work order. A status change is checked against the
// work_order machine with the person as actor.
type WorkOrderPatch struct {
	Title              *string          `json:"title"`
	Description        *string          `json:"description"`
	AcceptanceCriteria *[]string        `json:"acceptance_criteria"`
	RiskTier           *RiskTier        `json:"risk_tier"`
	Priority           *Priority        `json:"priority"`
	Labels             *[]string        `json:"labels"`
	Assignee           *Assignee        `json:"assignee"`
	Status             *WorkOrderStatus `json:"status"`
	// BlockedReason is required when Status is "blocked".
	BlockedReason *string `json:"blocked_reason"`
}

// WorkOrderFilter filters ListWorkOrders. Status may list several statuses
// separated by commas; Q matches key, title, description and labels.
type WorkOrderFilter struct {
	Status string
	Q      string
}

func normalizeAssignee(a *Assignee) (Assignee, error) {
	if a == nil || (a.Type == "" && a.ID == "") {
		return Assignee{Type: AssigneeAgent, ID: "factory"}, nil
	}
	switch a.Type {
	case AssigneeAgent:
		if a.ID == "" {
			a.ID = "factory"
		}
	case AssigneePerson:
		if a.ID == "" {
			return Assignee{}, errorf(ErrValidation, "a person assignee needs an id")
		}
	default:
		return Assignee{}, errorf(ErrValidation, "assignee.type must be agent or person")
	}
	return *a, nil
}

func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// CreateWorkOrder creates a work order in a project. Its status may be new,
// approved (the default: the creator's approval) or ready.
func (f *Factory) CreateWorkOrder(ctx context.Context, projectID string, in WorkOrderInput) (*WorkOrder, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, errorf(ErrValidation, "title is required")
	}
	if in.RiskTier == "" {
		in.RiskTier = TierT2 // anything not named is t2
	}
	if !in.RiskTier.Valid() {
		return nil, errorf(ErrValidation, "risk_tier must be t0, t1, t2 or t3")
	}
	if in.Priority == "" {
		in.Priority = PriorityNormal
	}
	if !in.Priority.valid() {
		return nil, errorf(ErrValidation, "priority must be critical, high, normal or low")
	}
	if in.Status == "" {
		in.Status = WOApproved
	}
	switch in.Status {
	case WONew, WOApproved, WOReady:
	default:
		return nil, errorf(ErrValidation, "a work order is created new, approved or ready")
	}
	if !in.ExecutionMode.Valid() {
		return nil, errorf(ErrValidation, "execution_mode must be pipeline, loop, swarm, or foreman")
	}
	assignee, err := normalizeAssignee(in.Assignee)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	n, err := f.store.NextSequence(ctx, "wo-"+p.ID)
	if err != nil {
		return nil, err
	}
	now := f.now()
	wo := &WorkOrder{
		ID: newID(), Key: fmt.Sprintf("%s-%d", p.Key, n), ProjectID: p.ID,
		Title: strings.TrimSpace(in.Title), Description: in.Description,
		AcceptanceCriteria: cleanList(in.AcceptanceCriteria), RiskTier: in.RiskTier, Priority: in.Priority,
		Labels: cleanList(in.Labels), Status: in.Status, Assignee: assignee, MissionIDs: []string{},
		ExecutionMode: in.ExecutionMode, ReleaseID: in.ReleaseID, TriggerID: in.TriggerID,
		CreatedBy: in.CreatedBy, CreatedAt: now, UpdatedAt: now,
	}
	if err := f.store.PutWorkOrder(ctx, wo); err != nil {
		return nil, err
	}
	f.emit(EventWorkOrderCreated, wo.ProjectID, wo.ID, "", wo)
	return wo, nil
}

// GetWorkOrder returns a work order.
func (f *Factory) GetWorkOrder(ctx context.Context, id string) (*WorkOrder, error) {
	return f.store.GetWorkOrder(ctx, id)
}

// ListWorkOrders lists a project's work orders, oldest first.
func (f *Factory) ListWorkOrders(ctx context.Context, projectID string, filter WorkOrderFilter) ([]*WorkOrder, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	all, err := f.store.ListWorkOrders(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var statuses []string
	if filter.Status != "" {
		statuses = strings.Split(filter.Status, ",")
	}
	q := strings.ToLower(strings.TrimSpace(filter.Q))
	out := []*WorkOrder{}
	for _, wo := range all {
		if len(statuses) > 0 && !slices.Contains(statuses, string(wo.Status)) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(wo.Key + "\n" + wo.Title + "\n" + wo.Description + "\n" + strings.Join(wo.Labels, "\n"))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, wo)
	}
	return out, nil
}

// UpdateWorkOrder changes a work order. Its text, tier and labels are fixed
// while a mission holds it (planning, in_mission, in_review) and once done.
func (f *Factory) UpdateWorkOrder(ctx context.Context, id string, patch WorkOrderPatch) (*WorkOrder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wo, err := f.store.GetWorkOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	held := wo.Status == WOPlanning || wo.Status == WOInMission || wo.Status == WOInReview || wo.Status == WODone ||
		(wo.Status == WOBlocked && (wo.BlockedFromStatus == WOPlanning || wo.BlockedFromStatus == WOInMission || wo.BlockedFromStatus == WOInReview))
	contentChange := patch.Title != nil || patch.Description != nil || patch.AcceptanceCriteria != nil ||
		patch.RiskTier != nil || patch.Labels != nil || patch.Assignee != nil
	if contentChange && held {
		return nil, errorf(ErrConflict, "%s is %s: its content is fixed while a mission holds it", wo.Key, wo.Status)
	}
	if patch.Title != nil {
		if strings.TrimSpace(*patch.Title) == "" {
			return nil, errorf(ErrValidation, "title may not be empty")
		}
		wo.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.Description != nil {
		wo.Description = *patch.Description
	}
	if patch.AcceptanceCriteria != nil {
		wo.AcceptanceCriteria = cleanList(*patch.AcceptanceCriteria)
	}
	if patch.RiskTier != nil {
		if !patch.RiskTier.Valid() {
			return nil, errorf(ErrValidation, "risk_tier must be t0, t1, t2 or t3")
		}
		wo.RiskTier = *patch.RiskTier
	}
	if patch.Priority != nil {
		if !patch.Priority.valid() {
			return nil, errorf(ErrValidation, "priority must be critical, high, normal or low")
		}
		wo.Priority = *patch.Priority
	}
	if patch.Labels != nil {
		wo.Labels = cleanList(*patch.Labels)
	}
	if patch.Assignee != nil {
		a, err := normalizeAssignee(patch.Assignee)
		if err != nil {
			return nil, err
		}
		wo.Assignee = a
	}
	if patch.Status != nil && *patch.Status != wo.Status {
		to := *patch.Status
		if !validWorkOrderStatus(to) {
			return nil, errorf(ErrValidation, "unknown status %q", to)
		}
		if held && to != WOCancelled {
			return nil, errorf(ErrConflict, "%s is held by a mission: retry or cancel the mission instead", wo.Key)
		}
		if held && to == WOCancelled {
			return nil, errorf(ErrConflict, "%s is held by a mission: cancel the mission first", wo.Key)
		}
		reason := ""
		if patch.BlockedReason != nil {
			reason = strings.TrimSpace(*patch.BlockedReason)
		}
		if err := moveWorkOrder(wo, to, ActorPerson, reason); err != nil {
			return nil, err
		}
	}
	wo.UpdatedAt = f.now()
	if err := f.store.PutWorkOrder(ctx, wo); err != nil {
		return nil, err
	}
	f.emit(EventWorkOrderUpdated, wo.ProjectID, wo.ID, "", wo)
	return wo, nil
}

/* ───────────────────────── missions ───────────────────────── */

// MissionFilter filters ListMissions; empty fields match anything. Status
// may list several statuses separated by commas.
type MissionFilter struct {
	ProjectID   string
	WorkOrderID string
	Status      string
}

// GetMission returns a mission.
func (f *Factory) GetMission(ctx context.Context, id string) (*Mission, error) {
	return f.store.GetMission(ctx, id)
}

// ListMissions lists missions, newest first.
func (f *Factory) ListMissions(ctx context.Context, filter MissionFilter) ([]*Mission, error) {
	all, err := f.store.ListMissions(ctx)
	if err != nil {
		return nil, err
	}
	var statuses []string
	if filter.Status != "" {
		statuses = strings.Split(filter.Status, ",")
	}
	out := []*Mission{}
	for i := len(all) - 1; i >= 0; i-- {
		m := all[i]
		if filter.ProjectID != "" && m.ProjectID != filter.ProjectID {
			continue
		}
		if filter.WorkOrderID != "" && m.WorkOrderID != filter.WorkOrderID {
			continue
		}
		if len(statuses) > 0 && !slices.Contains(statuses, string(m.Status)) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// StartWorkOrder presses Plan: it creates a mission for an approved or ready
// work order assigned to the factory and starts its workflow run.
func (f *Factory) StartWorkOrder(ctx context.Context, workOrderID string) (*Mission, error) {
	return f.startWorkOrderWithOptions(ctx, workOrderID, nil)
}

func (f *Factory) startWorkOrderForRelease(ctx context.Context, workOrderID string, rel *Release) (*Mission, error) {
	return f.startWorkOrderWithOptions(ctx, workOrderID, rel)
}

func (f *Factory) startWorkOrderWithOptions(ctx context.Context, workOrderID string, rel *Release) (*Mission, error) {
	if f.isClosed() {
		return nil, errorf(ErrConflict, "the factory is shut down")
	}
	f.mu.Lock()
	wo, err := f.store.GetWorkOrder(ctx, workOrderID)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	p, err := f.store.GetProject(ctx, wo.ProjectID)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if wo.Assignee.Type != AssigneeAgent {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "not_assigned_to_factory: %s is assigned to %s %s", wo.Key, wo.Assignee.Type, wo.Assignee.ID)
	}
	if !p.Settings.Simulated && f.cfg.Gateway == nil {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "provider_unavailable: no model gateway is configured; enable settings.simulated or configure a gateway")
	}
	if wo.Status != WOApproved && wo.Status != WOReady {
		f.mu.Unlock()
		return nil, errorf(ErrInvalidTransition, "%s is %s: only an approved or ready work order can be started", wo.Key, wo.Status)
	}
	if err := moveWorkOrder(wo, WOPlanning, ActorPerson, ""); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	seq, err := f.store.NextSequence(ctx, "mission-"+p.ID)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	now := f.now()
	n := len(wo.MissionIDs) + 1
	execMode := p.Settings.ExecutionMode.Effective()
	if wo.ExecutionMode != "" {
		execMode = wo.ExecutionMode
	}
	deliveryMode := p.Settings.DeliveryMode
	releaseID := wo.ReleaseID
	targetBranch := ""
	if rel != nil {
		deliveryMode = DeliveryRelease
		releaseID = rel.ID
		targetBranch = rel.Branch
	}
	m := &Mission{
		ID: newID(), Key: fmt.Sprintf("%s-M%d", p.Key, seq), ProjectID: p.ID, WorkOrderID: wo.ID,
		Status: MissionDraft, RiskTier: wo.RiskTier, Attempt: 1,
		Branch:        fmt.Sprintf("factory/%s-%d", wo.Key, n),
		Stages:        newStages(),
		ExecutionMode: execMode,
		DeliveryMode:  deliveryMode,
		ReleaseID:     releaseID,
		TriggerID:     wo.TriggerID,
		TargetBranch:  targetBranch,
		CreatedAt:     now, UpdatedAt: now,
	}
	m.Workspace = filepath.Join(f.cfg.WorkspaceRoot, p.Key, strings.ToLower(m.Key))
	wo.MissionIDs = append(wo.MissionIDs, m.ID)
	wo.UpdatedAt = now
	if err := f.store.PutMission(ctx, m); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if err := f.store.PutWorkOrder(ctx, wo); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	f.emit(EventMissionCreated, m.ProjectID, m.WorkOrderID, m.ID, m)
	f.emit(EventWorkOrderUpdated, wo.ProjectID, wo.ID, m.ID, wo)
	f.mu.Unlock()

	input := map[string]any{"mission_id": m.ID}
	// Swarm and Foreman plan dynamically inside their own orchestration stage;
	// mark the separate SA plan stage skipped so execution jumps straight in.
	if execMode == ModeSwarm || execMode == ModeForeman {
		input[kSkipPlan] = true
		_ = f.updateMission(ctx, m.ID, func(mm *Mission) error {
			if s := mm.Stage(StagePlan); s != nil {
				s.Status = StageSkipped
				s.Summary = fmt.Sprintf("handled internally by %s execution mode", execMode)
			}
			return nil
		})
	}
	if err := f.launch(m.ID, wfMission, input); err != nil {
		_, _ = f.blockMission(ctx, m.ID, "stage_error: could not start the mission workflow: "+err.Error())
		return nil, err
	}
	return f.store.GetMission(ctx, m.ID)
}

func newStages() []Stage {
	roles := map[string]Role{StagePlan: RoleSA, StageImplement: RoleDev, StageValidate: RoleAcceptance,
		StageCritic: RoleCritic, StageQA: RoleGate, StageMerge: RoleSystem}
	out := make([]Stage, 0, len(StageNames))
	for _, n := range StageNames {
		out = append(out, Stage{Name: n, Status: StagePending, Role: roles[n]})
	}
	return out
}

// CancelMission cancels a mission that has not merged (a person's act). Its
// work order returns to ready, a pending t3 approval is closed as cancelled
// (never as a decision), and the workflow run is stopped.
func (f *Factory) CancelMission(ctx context.Context, id, reason string) (*Mission, error) {
	f.mu.Lock()
	m, err := f.store.GetMission(ctx, id)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if reason == "" {
		reason = "cancelled by a person"
	}
	if err := moveMission(m, MissionCancelled, ActorPerson, reason); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	now := f.now()
	m.FinishedAt = &now
	for i := range m.Stages {
		if m.Stages[i].Status == StageRunning || m.Stages[i].Status == StageWaiting {
			m.Stages[i].Status = StageCancelled
			m.Stages[i].FinishedAt = &now
		}
	}
	if err := f.saveMissionLocked(ctx, m); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	f.closePendingApprovalsLocked(ctx, m.ID)
	f.syncWorkOrderLocked(ctx, m)
	f.mu.Unlock()

	// Stop the run, then remove the workspace once the run has let go of it.
	run := f.liveRun(m.ID)
	if run != nil {
		run.cancel()
	}
	f.wg.Add(1)
	go func(m *Mission) {
		defer f.wg.Done()
		if run != nil {
			<-run.done
		}
		f.cleanupWorkspace(m)
	}(m)
	return f.store.GetMission(ctx, id)
}

// RetryMission is a person resolving a blocked mission, or answering a t3
// review's requested changes: a new run of the mission starts on the same
// branch and workspace. A blocked mission re-plans; a mission with changes
// requested goes straight back to the builder with the reviewer's comment.
// The retry ladder starts again.
func (f *Factory) RetryMission(ctx context.Context, id string) (*Mission, error) {
	if f.isClosed() {
		return nil, errorf(ErrConflict, "the factory is shut down")
	}
	f.mu.Lock()
	m, err := f.store.GetMission(ctx, id)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if f.liveRun(m.ID) != nil {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "mission %s is still running", m.Key)
	}
	p, err := f.store.GetProject(ctx, m.ProjectID)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if !p.Settings.Simulated && f.cfg.Gateway == nil {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "provider_unavailable: no model gateway is configured")
	}
	input := map[string]any{"mission_id": m.ID}
	feedback := ""
	switch m.Status {
	case MissionBlocked:
		if err := moveMission(m, MissionPlanning, ActorPerson, ""); err != nil {
			f.mu.Unlock()
			return nil, err
		}
	case MissionChangesRequested:
		if err := moveMission(m, MissionInProgress, ActorPerson, ""); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		input["skip_plan"] = true
		if a := f.latestApprovalLocked(ctx, m.ID); a != nil && a.Status == ApprovalRejected {
			feedback = fmt.Sprintf("The t3 reviewer (%s) requested changes: %s", a.DecidedBy, a.Comment)
		}
	default:
		f.mu.Unlock()
		return nil, errorf(ErrInvalidTransition, "mission %s is %s: only a blocked mission or one with changes requested can be retried", m.Key, m.Status)
	}
	if feedback != "" {
		input["feedback"] = feedback
	}
	m.Attempt++
	m.QAFailures = 0
	m.MergeDecision = nil
	m.FinishedAt = nil
	for i := range m.Stages {
		if input["skip_plan"] == true && m.Stages[i].Name == StagePlan {
			continue
		}
		m.Stages[i].Status, m.Stages[i].Summary, m.Stages[i].Error = StagePending, "", ""
		m.Stages[i].StartedAt, m.Stages[i].FinishedAt = nil, nil
	}
	if err := f.saveMissionLocked(ctx, m); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	f.closePendingApprovalsLocked(ctx, m.ID)
	f.syncWorkOrderLocked(ctx, m)
	f.mu.Unlock()
	if err := f.launch(m.ID, wfMission, input); err != nil {
		_, _ = f.blockMission(ctx, m.ID, "stage_error: could not start the mission workflow: "+err.Error())
		return nil, err
	}
	return f.store.GetMission(ctx, m.ID)
}

// Wait blocks until the mission's current workflow run ends (or ctx ends).
// It returns at once when no run is live.
func (f *Factory) Wait(ctx context.Context, missionID string) error {
	run := f.liveRun(missionID)
	if run == nil {
		return nil
	}
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

/* ───────────────────────── receipts, keys ───────────────────────── */

// GetReceipt returns a receipt.
func (f *Factory) GetReceipt(ctx context.Context, id string) (*Receipt, error) {
	return f.store.GetReceipt(ctx, id)
}

// VerifyResult is the answer of VerifyReceipt.
type VerifyResult struct {
	Valid  bool   `json:"valid"`
	Reason string `json:"reason"`
}

// VerifyReceipt verifies a receipt's signature against the factory's key and
// that it is for the exact head it claims: against headSHA when given, else
// against its mission's current head when the mission is known.
func (f *Factory) VerifyReceipt(ctx context.Context, r *Receipt, headSHA string) VerifyResult {
	if err := f.signer.Verify(r); err != nil {
		return VerifyResult{Valid: false, Reason: err.Error()}
	}
	want := headSHA
	if want == "" && r.MissionID != "" {
		if m, err := f.store.GetMission(ctx, r.MissionID); err == nil {
			want = m.HeadSHA
		}
	}
	if want != "" {
		if err := f.signer.VerifyFor(r, want); err != nil {
			return VerifyResult{Valid: false, Reason: err.Error()}
		}
		return VerifyResult{Valid: true, Reason: fmt.Sprintf("signature verified with %s; the receipt is for head %s", r.KeyID, short(r.HeadSHA))}
	}
	return VerifyResult{Valid: true, Reason: fmt.Sprintf("signature verified with %s; valid only for head %s", r.KeyID, short(r.HeadSHA))}
}

// PublicKey returns the receipt key's public half.
func (f *Factory) PublicKey() KeyInfo { return f.signer.Info() }

/* ───────────────────────── approvals ───────────────────────── */

// ListApprovals lists approvals, oldest first, optionally by status.
func (f *Factory) ListApprovals(ctx context.Context, status string) ([]*Approval, error) {
	all, err := f.store.ListApprovals(ctx)
	if err != nil {
		return nil, err
	}
	out := []*Approval{}
	for _, a := range all {
		if status == "" || string(a.Status) == status {
			out = append(out, a)
		}
	}
	return out, nil
}

// GetApproval returns an approval.
func (f *Factory) GetApproval(ctx context.Context, id string) (*Approval, error) {
	return f.store.GetApproval(ctx, id)
}

// ApprovalDecision is a person's decision on an approval.
type ApprovalDecision struct {
	Comment   string `json:"comment"`
	DecidedBy string `json:"decided_by"`
}

func validatePerson(who string) error {
	who = strings.TrimSpace(who)
	if who == "" {
		return errorf(ErrValidation, "decided_by is required: only a person approves")
	}
	l := strings.ToLower(who)
	for _, prefix := range []string{"agent", "system", "factory", "bot", "worker"} {
		if l == prefix || strings.HasPrefix(l, prefix+":") || strings.HasSuffix(l, "[bot]") {
			return errorf(ErrForbidden, "%q is not a person: only a person decides a t3 review", who)
		}
	}
	return nil
}

// ApproveApproval records one person's approval of a t3 review. It is
// refused unless the mission is awaiting review and the approval is for the
// mission's current, passing, verified receipt at its current head.
func (f *Factory) ApproveApproval(ctx context.Context, id string, d ApprovalDecision) (*Approval, error) {
	return f.decide(ctx, id, d, ApprovalApproved)
}

// RejectApproval records one person's rejection (changes requested). The
// mission moves to changes_requested and never merges on this receipt.
func (f *Factory) RejectApproval(ctx context.Context, id string, d ApprovalDecision) (*Approval, error) {
	return f.decide(ctx, id, d, ApprovalRejected)
}

func (f *Factory) decide(ctx context.Context, id string, d ApprovalDecision, to ApprovalStatus) (*Approval, error) {
	if err := validatePerson(d.DecidedBy); err != nil {
		return nil, err
	}
	f.mu.Lock()
	a, err := f.store.GetApproval(ctx, id)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if a.Status != ApprovalPending {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "approval is already %s", a.Status)
	}
	m, err := f.store.GetMission(ctx, a.MissionID)
	if err != nil {
		f.mu.Unlock()
		return nil, err
	}
	if m.Status != MissionAwaitingReview {
		f.mu.Unlock()
		return nil, errorf(ErrConflict, "mission %s is %s, not awaiting_review", m.Key, m.Status)
	}
	if to == ApprovalApproved {
		r, err := f.store.GetReceipt(ctx, a.ReceiptID)
		if err != nil {
			f.mu.Unlock()
			return nil, errorf(ErrConflict, "receipt_not_pass: the approval's receipt is missing")
		}
		if r.Verdict != VerdictPass {
			f.mu.Unlock()
			return nil, errorf(ErrConflict, "receipt_not_pass: the receipt's verdict is %s", r.Verdict)
		}
		if m.ReceiptID != a.ReceiptID || !strings.EqualFold(m.HeadSHA, a.HeadSHA) {
			f.mu.Unlock()
			return nil, errorf(ErrConflict, "receipt_stale: the approval is for receipt %s at %s; the mission is at %s", a.ReceiptID, short(a.HeadSHA), short(m.HeadSHA))
		}
		if err := f.signer.VerifyFor(r, m.HeadSHA); err != nil {
			f.mu.Unlock()
			return nil, errorf(ErrConflict, "receipt_unverified: %v", err)
		}
	}
	now := f.now()
	a.Status, a.DecidedBy, a.DecidedAt, a.Comment = to, strings.TrimSpace(d.DecidedBy), &now, d.Comment
	if err := f.store.PutApproval(ctx, a); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	f.emit(EventApprovalDecided, a.ProjectID, a.WorkOrderID, a.MissionID, a)
	if to == ApprovalRejected {
		verdict := f.evaluateLocked(ctx, m, a)
		m.MergeDecision = &MergeDecision{Tier: m.RiskTier, Decision: verdict.Decision, Reason: verdict.Reason, Mismatches: verdict.Mismatches, DecidedAt: now}
		if st := m.Stage(StageMerge); st != nil {
			st.Status, st.Summary, st.FinishedAt = StageFailed, "t3 review: changes requested by "+a.DecidedBy, &now
		}
		if err := moveMission(m, MissionChangesRequested, ActorPerson, ""); err == nil {
			_ = f.saveMissionLocked(ctx, m)
			f.emit(EventMergeDecided, m.ProjectID, m.WorkOrderID, m.ID, m.MergeDecision)
			f.syncWorkOrderLocked(ctx, m)
		}
	}
	f.mu.Unlock()

	// Wake the waiting run (it re-reads the approval from the store; the
	// signal carries no authority). Without a live run, the merge runs as
	// its own workflow.
	if runID := f.liveRunID(m.ID); runID != "" {
		if err := f.engine.SendSignalTo(ctx, runID, signalReview, a.ID); err == nil {
			return a, nil
		}
	}
	if to == ApprovalApproved {
		if err := f.launch(m.ID, wfMerge, map[string]any{"mission_id": m.ID}); err != nil {
			f.log.Error("factory: starting the merge run failed", "mission", m.Key, "err", err)
		}
	}
	return a, nil
}

func (f *Factory) latestApprovalLocked(ctx context.Context, missionID string) *Approval {
	all, err := f.store.ListApprovals(ctx)
	if err != nil {
		return nil
	}
	var latest *Approval
	for _, a := range all {
		if a.MissionID == missionID {
			latest = a
		}
	}
	return latest
}

func (f *Factory) closePendingApprovalsLocked(ctx context.Context, missionID string) {
	all, err := f.store.ListApprovals(ctx)
	if err != nil {
		return
	}
	for _, a := range all {
		if a.MissionID == missionID && a.Status == ApprovalPending {
			a.Status = ApprovalCancelled
			if f.store.PutApproval(ctx, a) == nil {
				f.emit(EventApprovalDecided, a.ProjectID, a.WorkOrderID, a.MissionID, a)
			}
		}
	}
}

/* ───────────────────────── stats ───────────────────────── */

// Stats counts work orders and missions by status, and recent throughput.
func (f *Factory) Stats(ctx context.Context) (*Stats, error) {
	wos, err := f.store.ListWorkOrders(ctx, "")
	if err != nil {
		return nil, err
	}
	ms, err := f.store.ListMissions(ctx)
	if err != nil {
		return nil, err
	}
	as, err := f.store.ListApprovals(ctx)
	if err != nil {
		return nil, err
	}
	now := f.now()
	st := &Stats{WorkOrders: map[WorkOrderStatus]int{}, Missions: map[MissionStatus]int{}, GeneratedAt: now}
	for _, wo := range wos {
		st.WorkOrders[wo.Status]++
	}
	for _, m := range ms {
		st.Missions[m.Status]++
		if m.Status == MissionMerged && m.FinishedAt != nil {
			age := now.Sub(*m.FinishedAt)
			if age <= 24*time.Hour {
				st.MergedLast24h++
			}
			if age <= 7*24*time.Hour {
				st.MergedLast7d++
			}
		}
	}
	for _, a := range as {
		if a.Status == ApprovalPending {
			st.PendingReviews++
		}
	}
	st.Throughput = float64(st.MergedLast7d) / 7
	return st, nil
}
