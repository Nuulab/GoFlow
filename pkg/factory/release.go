package factory

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// ReleaseStatus tracks a Release Factory batch through scoping, staging assembly,
// batch verification, single human approval, and promotion to the default branch.
type ReleaseStatus string

const (
	ReleasePlanning         ReleaseStatus = "planning"
	ReleaseBuilding         ReleaseStatus = "building"
	ReleaseStaging          ReleaseStatus = "staging"
	ReleaseAwaitingApproval ReleaseStatus = "awaiting_approval"
	ReleasePromoted         ReleaseStatus = "promoted"
	ReleaseRejected         ReleaseStatus = "rejected"
	ReleaseFailed           ReleaseStatus = "failed"
)

// Release represents a Release Factory batch: multiple planned work orders built
// in parallel, assembled onto a staging branch, verified together with one signed
// batch Receipt, and approved by a human as a single unit before promotion to main.
type Release struct {
	ID           string        `json:"id"`
	Key          string        `json:"key"`
	ProjectID    string        `json:"project_id"`
	Name         string        `json:"name"`
	Description  string        `json:"description,omitempty"`
	Branch       string        `json:"branch"` // e.g. release/GF-R1
	BaseSHA      string        `json:"base_sha,omitempty"`
	HeadSHA      string        `json:"head_sha,omitempty"`
	MergeSHA     string        `json:"merge_sha,omitempty"`
	StagingURL   string        `json:"staging_url,omitempty"`
	WorkOrderIDs []string      `json:"work_order_ids"`
	MissionIDs   []string      `json:"mission_ids,omitempty"`
	Status       ReleaseStatus `json:"status"`
	ReceiptID    string        `json:"receipt_id,omitempty"`
	ApprovalID   string        `json:"approval_id,omitempty"`
	ApprovedBy   string        `json:"approved_by,omitempty"`
	Comment      string        `json:"comment,omitempty"`
	Error        string        `json:"error,omitempty"`
	CreatedBy    string        `json:"created_by,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
	PromotedAt   *time.Time    `json:"promoted_at,omitempty"`
}

// ReleaseInput creates a new Release Factory batch.
type ReleaseInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	StagingURL   string   `json:"staging_url,omitempty"`
	WorkOrderIDs []string `json:"work_order_ids"`
	CreatedBy    string   `json:"created_by,omitempty"`
}

// CreateRelease scopes a Release Factory batch of work orders upfront.
func (f *Factory) CreateRelease(ctx context.Context, projectID string, in ReleaseInput) (*Release, error) {
	p, err := f.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errorf(ErrValidation, "release name is required")
	}
	if len(in.WorkOrderIDs) == 0 {
		return nil, errorf(ErrValidation, "release requires at least one work_order_id")
	}
	seen := map[string]bool{}
	cleanWOs := make([]string, 0, len(in.WorkOrderIDs))
	for _, id := range in.WorkOrderIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		wo, err := f.store.GetWorkOrder(ctx, id)
		if err != nil {
			return nil, err
		}
		if wo.ProjectID != p.ID {
			return nil, errorf(ErrValidation, "work order %s does not belong to project %s", wo.Key, p.Key)
		}
		seen[id] = true
		cleanWOs = append(cleanWOs, id)
	}

	seq, err := f.store.NextSequence(ctx, "release-"+p.ID)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s-R%d", p.Key, seq)
	now := f.now()
	rel := &Release{
		ID:           newID(),
		Key:          key,
		ProjectID:    p.ID,
		Name:         strings.TrimSpace(in.Name),
		Description:  strings.TrimSpace(in.Description),
		Branch:       "release/" + key,
		StagingURL:   strings.TrimSpace(in.StagingURL),
		WorkOrderIDs: cleanWOs,
		Status:       ReleasePlanning,
		CreatedBy:    in.CreatedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	// Tag each work order with this ReleaseID.
	for _, woID := range cleanWOs {
		if wo, err := f.store.GetWorkOrder(ctx, woID); err == nil {
			wo.ReleaseID = rel.ID
			wo.UpdatedAt = now
			_ = f.store.PutWorkOrder(ctx, wo)
		}
	}

	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}
	f.emit(EventReleaseCreated, p.ID, "", "", rel)
	return rel, nil
}

// GetRelease returns a Release by ID.
func (f *Factory) GetRelease(ctx context.Context, id string) (*Release, error) {
	return f.ext.GetRelease(ctx, id)
}

// ListReleases lists all Releases for a project.
func (f *Factory) ListReleases(ctx context.Context, projectID string) ([]*Release, error) {
	if projectID != "" {
		if _, err := f.store.GetProject(ctx, projectID); err != nil {
			return nil, err
		}
	}
	return f.ext.ListReleases(ctx, projectID)
}

// StartRelease creates the staging branch (release/<key>) and starts all scoped
// work orders in parallel, routing each mission to assemble onto the staging branch.
func (f *Factory) StartRelease(ctx context.Context, releaseID string) (*Release, error) {
	rel, err := f.ext.GetRelease(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	if rel.Status != ReleasePlanning && rel.Status != ReleaseFailed {
		return nil, errorf(ErrInvalidTransition, "release %s is %s; only planning or failed releases can start", rel.Key, rel.Status)
	}
	p, err := f.store.GetProject(ctx, rel.ProjectID)
	if err != nil {
		return nil, err
	}

	if p.Repo.Provider == ProviderLocal {
		baseSHA, err := ensureBranch(ctx, p.Repo.Path, rel.Branch, p.Repo.DefaultBranch)
		if err != nil {
			return nil, fmt.Errorf("create staging branch %s: %w", rel.Branch, err)
		}
		rel.BaseSHA = baseSHA
		rel.HeadSHA = baseSHA
	}

	rel.Status = ReleaseBuilding
	rel.Error = ""
	rel.UpdatedAt = f.now()
	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}

	missionIDs := make([]string, 0, len(rel.WorkOrderIDs))
	for _, woID := range rel.WorkOrderIDs {
		m, err := f.startWorkOrderForRelease(ctx, woID, rel)
		if err != nil {
			rel.Status = ReleaseFailed
			rel.Error = fmt.Sprintf("start work order %s: %v", woID, err)
			rel.UpdatedAt = f.now()
			_ = f.ext.PutRelease(ctx, rel)
			return nil, err
		}
		missionIDs = append(missionIDs, m.ID)
	}

	rel.MissionIDs = missionIDs
	rel.UpdatedAt = f.now()
	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}
	f.emit(EventReleaseUpdated, p.ID, "", "", rel)
	return rel, nil
}

// AssembleRelease verifies that every mission in the release has merged onto the
// staging branch, runs the full project check suite at the staging branch head,
// signs an Ed25519 batch Receipt, and moves the release to awaiting_approval.
func (f *Factory) AssembleRelease(ctx context.Context, releaseID string) (*Release, error) {
	rel, err := f.ext.GetRelease(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	p, err := f.store.GetProject(ctx, rel.ProjectID)
	if err != nil {
		return nil, err
	}

	for _, mID := range rel.MissionIDs {
		m, err := f.store.GetMission(ctx, mID)
		if err != nil {
			return nil, err
		}
		if m.Status != MissionMerged {
			return nil, errorf(ErrConflict, "mission %s is %s; all release missions must merge into staging before assembly", m.Key, m.Status)
		}
	}

	rel.Status = ReleaseStaging
	rel.UpdatedAt = f.now()
	_ = f.ext.PutRelease(ctx, rel)

	var headSHA string
	var results []CheckResult
	if p.Repo.Provider == ProviderLocal {
		stageWS := filepath.Join(f.cfg.WorkspaceRoot, p.Key, "release-"+strings.ToLower(rel.Key))
		defer removeWorktree(ctx, p.Repo.Path, stageWS)

		// Checkout staging branch in an isolated worktree to run batch integration checks.
		sha, err := revParse(ctx, p.Repo.Path, "refs/heads/"+rel.Branch)
		if err != nil {
			return nil, fmt.Errorf("staging branch %s not found: %w", rel.Branch, err)
		}
		headSHA = sha
		if _, err := git(ctx, p.Repo.Path, "worktree", "add", "--detach", stageWS, sha); err != nil {
			return nil, fmt.Errorf("staging worktree: %w", err)
		}
		results = runChecks(ctx, stageWS, p.Settings.Checks)
	}

	verdict := VerdictPass
	if len(results) == 0 {
		verdict = VerdictFail
	}
	for _, r := range results {
		if r.Status != CheckPass {
			verdict = VerdictFail
		}
	}

	rec := &Receipt{
		ID:        newID(),
		MissionID: rel.ID,
		Repo:      p.Repo.FullName(),
		Branch:    rel.Branch,
		HeadSHA:   headSHA,
		Checks:    results,
		Verdict:   verdict,
		CreatedAt: f.now().Truncate(time.Second),
	}
	if err := f.signer.Sign(rec); err != nil {
		return nil, err
	}
	if err := f.store.PutReceipt(ctx, rec); err != nil {
		return nil, err
	}
	rel.HeadSHA = headSHA
	rel.ReceiptID = rec.ID

	if verdict != VerdictPass {
		rel.Status = ReleaseFailed
		rel.Error = fmt.Sprintf("staging batch receipt %s failed", rec.ID)
		rel.UpdatedAt = f.now()
		_ = f.ext.PutRelease(ctx, rel)
		f.emit(EventReleaseUpdated, p.ID, "", "", rel)
		return rel, errorf(ErrConflict, "%s", rel.Error)
	}

	now := f.now()
	approval := &Approval{
		ID:          newID(),
		MissionID:   rel.ID,
		ProjectID:   p.ID,
		WorkOrderID: strings.Join(rel.WorkOrderIDs, ","),
		Kind:        ApprovalKindRelease,
		Status:      ApprovalPending,
		RequestedAt: now,
		ReceiptID:   rec.ID,
		HeadSHA:     headSHA,
	}
	if err := f.store.PutApproval(ctx, approval); err != nil {
		return nil, err
	}

	rel.ApprovalID = approval.ID
	rel.Status = ReleaseAwaitingApproval
	rel.UpdatedAt = now
	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}
	f.emit(EventApprovalRequested, p.ID, "", rel.ID, approval)
	f.emit(EventReleaseUpdated, p.ID, "", "", rel)
	return rel, nil
}

// ApproveRelease records a human's batch approval and promotes the verified
// staging branch (release/<key>) into the project's default branch.
func (f *Factory) ApproveRelease(ctx context.Context, releaseID, decidedBy, comment string) (*Release, error) {
	if strings.TrimSpace(decidedBy) == "" {
		return nil, errorf(ErrValidation, "decided_by is required")
	}
	rel, err := f.ext.GetRelease(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	if rel.Status != ReleaseAwaitingApproval {
		return nil, errorf(ErrInvalidTransition, "release %s is %s; only awaiting_approval releases can be promoted", rel.Key, rel.Status)
	}
	p, err := f.store.GetProject(ctx, rel.ProjectID)
	if err != nil {
		return nil, err
	}
	rec, err := f.store.GetReceipt(ctx, rel.ReceiptID)
	if err != nil {
		return nil, err
	}
	if err := f.signer.Verify(rec); err != nil {
		return nil, errorf(ErrConflict, "release receipt does not verify: %v", err)
	}
	if rec.Verdict != VerdictPass {
		return nil, errorf(ErrConflict, "release receipt verdict is %s", rec.Verdict)
	}

	now := f.now()
	if rel.ApprovalID != "" {
		if a, err := f.store.GetApproval(ctx, rel.ApprovalID); err == nil {
			a.Status = ApprovalApproved
			a.DecidedBy = strings.TrimSpace(decidedBy)
			a.DecidedAt = &now
			a.Comment = strings.TrimSpace(comment)
			_ = f.store.PutApproval(ctx, a)
			f.emit(EventApprovalDecided, p.ID, "", rel.ID, a)
		}
	}

	if p.Repo.Provider == ProviderLocal {
		msg := fmt.Sprintf("Release %s: %s\n\nApproved by: %s\nFactory-Release: %s\nFactory-Receipt: %s",
			rel.Key, rel.Name, decidedBy, rel.Key, rel.ReceiptID)
		f.mergeMu.Lock()
		mergeSHA, err := mergeLocal(ctx, p.Repo.Path, p.Repo.DefaultBranch, rel.Branch, rel.HeadSHA, msg)
		f.mergeMu.Unlock()
		if err != nil {
			rel.Status = ReleaseFailed
			rel.Error = "promote merge failed: " + err.Error()
			rel.UpdatedAt = f.now()
			_ = f.ext.PutRelease(ctx, rel)
			return nil, err
		}
		rel.MergeSHA = mergeSHA
	}

	rel.Status = ReleasePromoted
	rel.ApprovedBy = strings.TrimSpace(decidedBy)
	rel.Comment = strings.TrimSpace(comment)
	rel.PromotedAt = &now
	rel.UpdatedAt = now
	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}
	f.emit(EventReleasePromoted, p.ID, "", "", rel)
	return rel, nil
}

// RejectRelease rejects a release awaiting approval without promoting to main.
func (f *Factory) RejectRelease(ctx context.Context, releaseID, decidedBy, comment string) (*Release, error) {
	if strings.TrimSpace(decidedBy) == "" {
		return nil, errorf(ErrValidation, "decided_by is required")
	}
	rel, err := f.ext.GetRelease(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	if rel.Status != ReleaseAwaitingApproval {
		return nil, errorf(ErrInvalidTransition, "release %s is %s", rel.Key, rel.Status)
	}
	now := f.now()
	if rel.ApprovalID != "" {
		if a, err := f.store.GetApproval(ctx, rel.ApprovalID); err == nil {
			a.Status = ApprovalRejected
			a.DecidedBy = strings.TrimSpace(decidedBy)
			a.DecidedAt = &now
			a.Comment = strings.TrimSpace(comment)
			_ = f.store.PutApproval(ctx, a)
			f.emit(EventApprovalDecided, rel.ProjectID, "", rel.ID, a)
		}
	}
	rel.Status = ReleaseRejected
	rel.ApprovedBy = strings.TrimSpace(decidedBy)
	rel.Comment = strings.TrimSpace(comment)
	rel.UpdatedAt = now
	if err := f.ext.PutRelease(ctx, rel); err != nil {
		return nil, err
	}
	f.emit(EventReleaseUpdated, rel.ProjectID, "", "", rel)
	return rel, nil
}
