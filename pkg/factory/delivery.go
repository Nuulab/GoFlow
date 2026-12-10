package factory

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Additional mismatch codes emitted by PR, Fleet, and Dark delivery modes.
const (
	MismatchPRFactoryRequiresHuman = "pr_factory_requires_human"
	MismatchFleetLabelNotAllowed   = "fleet_label_not_allowed"
	MismatchFleetPathNotAllowed    = "fleet_path_not_allowed"
	MismatchFleetPathDenied        = "fleet_path_denied"
	MismatchFleetDiffTooLarge      = "fleet_diff_too_large"
	MismatchFleetTierTooHigh       = "fleet_tier_too_high"
	MismatchDarkRiskNotAcked       = "dark_risk_not_acknowledged"
	MismatchDarkDebtExceeded       = "dark_comprehension_debt_exceeded"
)

// DeliveryMergeInput extends MergeInput with delivery mode, work order labels,
// diff stats, and Fleet/Dark policies.
type DeliveryMergeInput struct {
	MergeInput
	DeliveryMode DeliveryMode
	Labels       []string
	DiffStats    *DiffStats
	Fleet        *FleetPolicy
	Dark         *DarkPolicy
	Debt         *ComprehensionDebt
	// StagingBranch is non-empty when merging a Release Factory mission onto a staging branch.
	StagingBranch string
}

// DecideDeliveryMerge evaluates the merge decision across all five factory delivery models:
//   - Default / Tiered: delegates directly to DecideMerge.
//   - PR Factory (DeliveryPR): requires one human approval on every PR regardless of tier.
//   - Release Factory (DeliveryRelease): auto-merges verified missions onto the staging branch
//     (release/<key>); humans approve the assembled Release batch before promoting to main.
//   - Fleet Factory (DeliveryFleet): auto-merges with zero human review ONLY when all narrow
//     FleetPolicy guardrails (labels, paths, diff bounds, max tier) pass; otherwise defers to a person.
//   - Dark Factory (DeliveryDark): ships verified changes straight to main with zero human review
//     (including t3 when explicitly enabled), subject to risk acknowledgement & debt thresholds.
func DecideDeliveryMerge(in DeliveryMergeInput) MergeVerdict {
	// Always validate the core receipt, signature, freshness, tier, and rejection invariants first.
	base := DecideMerge(in.MergeInput)
	if base.Decision == DecisionBlocked {
		return base
	}

	approvedForHead := isApprovedForHead(in.Approval, in.Receipt, in.HeadSHA)

	switch in.DeliveryMode {
	case DeliveryDefault, "tiered":
		return base

	case DeliveryPR:
		if approvedForHead {
			return MergeVerdict{
				Decision:   DecisionNeedsApproval,
				Permit:     true,
				Mismatches: []string{MismatchPRFactoryRequiresHuman},
				Reason: fmt.Sprintf("PR Factory: %s approved by %s for receipt %s at head %s",
					in.Tier, in.Approval.DecidedBy, in.Approval.ReceiptID, short(in.HeadSHA)),
			}
		}
		return MergeVerdict{
			Decision:   DecisionNeedsApproval,
			Permit:     false,
			Mismatches: []string{MismatchPRFactoryRequiresHuman},
			Reason:     fmt.Sprintf("PR Factory requires a human to review and approve every PR (tier %s, head %s)", in.Tier, short(in.HeadSHA)),
		}

	case DeliveryRelease:
		// Missions in a Release Factory assemble onto the staging branch once their QA receipt passes;
		// human review happens at the Release batch level before promoting staging → main.
		if in.StagingBranch != "" {
			return MergeVerdict{
				Decision: DecisionAutoMerge,
				Permit:   true,
				Reason:   fmt.Sprintf("Release Factory: verified head %s assembles onto staging branch %s for batch review", short(in.HeadSHA), in.StagingBranch),
			}
		}
		return base

	case DeliveryFleet:
		mismatches, reasons := evaluateFleetPolicy(in)
		if len(mismatches) == 0 {
			return MergeVerdict{
				Decision: DecisionAutoMerge,
				Permit:   true,
				Reason:   fmt.Sprintf("Fleet Factory: narrow-scope guardrails and verified receipt passed for %s at %s", in.Tier, short(in.HeadSHA)),
			}
		}
		if approvedForHead {
			return MergeVerdict{
				Decision:   DecisionNeedsApproval,
				Permit:     true,
				Mismatches: mismatches,
				Reason: fmt.Sprintf("Fleet Factory deferred (%s); approved by %s for receipt %s at %s",
					strings.Join(reasons, "; "), in.Approval.DecidedBy, in.Approval.ReceiptID, short(in.HeadSHA)),
			}
		}
		return MergeVerdict{
			Decision:   DecisionNeedsApproval,
			Permit:     false,
			Mismatches: mismatches,
			Reason:     "Fleet Factory deferred to human review: " + strings.Join(reasons, "; "),
		}

	case DeliveryDark:
		dp := DarkPolicy{}
		if in.Dark != nil {
			dp = *in.Dark
		}
		if !dp.AcknowledgeRisk {
			if approvedForHead {
				return MergeVerdict{
					Decision:   DecisionNeedsApproval,
					Permit:     true,
					Mismatches: []string{MismatchDarkRiskNotAcked},
					Reason:     fmt.Sprintf("Dark Factory risk not acknowledged; approved by %s", in.Approval.DecidedBy),
				}
			}
			return MergeVerdict{
				Decision:   DecisionNeedsApproval,
				Permit:     false,
				Mismatches: []string{MismatchDarkRiskNotAcked},
				Reason:     "Dark Factory requires dark.acknowledge_risk=true; deferring to human review",
			}
		}
		if dp.PauseOnDebtThreshold {
			limit := dp.MaxDebtLines
			if limit <= 0 {
				limit = 2000
			}
			if in.Debt != nil && in.Debt.UnreviewedLines >= limit {
				if approvedForHead {
					return MergeVerdict{
						Decision:   DecisionNeedsApproval,
						Permit:     true,
						Mismatches: []string{MismatchDarkDebtExceeded},
						Reason:     fmt.Sprintf("Dark Factory comprehension debt (%d lines) cleared by %s", in.Debt.UnreviewedLines, in.Approval.DecidedBy),
					}
				}
				return MergeVerdict{
					Decision:   DecisionNeedsApproval,
					Permit:     false,
					Mismatches: []string{MismatchDarkDebtExceeded},
					Reason:     fmt.Sprintf("Dark Factory paused: comprehension debt (%d unreviewed lines) reached limit (%d)", in.Debt.UnreviewedLines, limit),
				}
			}
		}
		if in.Tier == TierT3 && !dp.AllowT3AutoMerge {
			return base
		}
		return MergeVerdict{
			Decision: DecisionAutoMerge,
			Permit:   true,
			Reason:   fmt.Sprintf("Dark Factory: verified passing receipt for %s at %s ships autonomously (unreviewed)", in.Tier, short(in.HeadSHA)),
		}
	}

	return base
}

func isApprovedForHead(a *Approval, r *Receipt, headSHA string) bool {
	return a != nil && r != nil &&
		a.Status == ApprovalApproved &&
		a.DecidedBy != "" &&
		a.ReceiptID == r.ID &&
		strings.EqualFold(a.HeadSHA, headSHA)
}

func evaluateFleetPolicy(in DeliveryMergeInput) (codes []string, reasons []string) {
	fp := FleetPolicy{
		AllowedLabels:   DefaultFleetLabels,
		MaxFilesChanged: 20,
		MaxLinesChanged: 500,
		MaxTier:         TierT2,
	}
	if in.Fleet != nil {
		if len(in.Fleet.AllowedLabels) > 0 {
			fp.AllowedLabels = in.Fleet.AllowedLabels
		}
		if len(in.Fleet.AllowedPaths) > 0 {
			fp.AllowedPaths = in.Fleet.AllowedPaths
		}
		if len(in.Fleet.DeniedPaths) > 0 {
			fp.DeniedPaths = in.Fleet.DeniedPaths
		}
		if in.Fleet.MaxFilesChanged > 0 {
			fp.MaxFilesChanged = in.Fleet.MaxFilesChanged
		}
		if in.Fleet.MaxLinesChanged > 0 {
			fp.MaxLinesChanged = in.Fleet.MaxLinesChanged
		}
		if in.Fleet.MaxTier != "" {
			fp.MaxTier = in.Fleet.MaxTier
		}
	}

	// Tier check (Fleet Factory never auto-merges t3 by default).
	if tierRank(in.Tier) > tierRank(fp.MaxTier) {
		codes = append(codes, MismatchFleetTierTooHigh)
		reasons = append(reasons, fmt.Sprintf("tier %s exceeds fleet max_tier %s", in.Tier, fp.MaxTier))
	}

	// Label check: work order must match at least one allowed narrow task label.
	if len(fp.AllowedLabels) > 0 {
		matched := false
		for _, l := range in.Labels {
			if slices.ContainsFunc(fp.AllowedLabels, func(a string) bool { return strings.EqualFold(a, l) }) {
				matched = true
				break
			}
		}
		if !matched {
			codes = append(codes, MismatchFleetLabelNotAllowed)
			reasons = append(reasons, fmt.Sprintf("work order labels %v do not match allowed fleet labels %v", in.Labels, fp.AllowedLabels))
		}
	}

	if in.DiffStats != nil {
		if fp.MaxFilesChanged > 0 && in.DiffStats.FilesChanged > fp.MaxFilesChanged {
			codes = append(codes, MismatchFleetDiffTooLarge)
			reasons = append(reasons, fmt.Sprintf("%d files changed exceeds fleet max %d", in.DiffStats.FilesChanged, fp.MaxFilesChanged))
		}
		if fp.MaxLinesChanged > 0 && in.DiffStats.TotalLines() > fp.MaxLinesChanged {
			codes = append(codes, MismatchFleetDiffTooLarge)
			reasons = append(reasons, fmt.Sprintf("%d lines changed exceeds fleet max %d", in.DiffStats.TotalLines(), fp.MaxLinesChanged))
		}
		for _, p := range in.DiffStats.ChangedPaths {
			slash := filepath.ToSlash(p)
			if len(fp.AllowedPaths) > 0 {
				ok := false
				for _, pat := range fp.AllowedPaths {
					if matchPathPattern(slash, pat) {
						ok = true
						break
					}
				}
				if !ok {
					codes = append(codes, MismatchFleetPathNotAllowed)
					reasons = append(reasons, fmt.Sprintf("changed path %q is outside fleet allowed_paths", slash))
					break
				}
			}
			for _, pat := range fp.DeniedPaths {
				if matchPathPattern(slash, pat) {
					codes = append(codes, MismatchFleetPathDenied)
					reasons = append(reasons, fmt.Sprintf("changed path %q matches fleet denied_paths %q", slash, pat))
					break
				}
			}
		}
	}
	return codes, reasons
}

func tierRank(t RiskTier) int {
	switch t {
	case TierT0:
		return 0
	case TierT1:
		return 1
	case TierT2:
		return 2
	case TierT3:
		return 3
	default:
		return 99
	}
}

// recordDarkMerge updates cumulative comprehension-debt metrics after an unreviewed Dark Factory merge.
func (f *Factory) recordDarkMerge(ctx context.Context, p *Project, m *Mission) {
	if p == nil || m == nil || m.DeliveryMode != DeliveryDark {
		return
	}
	if m.MergeDecision != nil && m.MergeDecision.Decision != DecisionAutoMerge {
		return // human reviewed it
	}
	debt, _ := f.ext.GetComprehensionDebt(ctx, p.ID)
	if debt == nil {
		debt = &ComprehensionDebt{}
	}
	debt.UnreviewedMerges++
	if m.DiffStats != nil {
		debt.UnreviewedLines += m.DiffStats.TotalLines()
		debt.UnreviewedFiles += m.DiffStats.FilesChanged
	}
	if m.RiskTier == TierT3 {
		debt.UnreviewedT3++
	}
	debt.LastShippedAt = f.now()

	limit := 2000
	if p.Settings.Dark != nil && p.Settings.Dark.MaxDebtLines > 0 {
		limit = p.Settings.Dark.MaxDebtLines
	}
	if debt.UnreviewedLines >= limit {
		debt.WarningActive = true
		f.emit(EventComprehensionDebtWarning, p.ID, m.WorkOrderID, m.ID, debt)
	}
	_ = f.ext.PutComprehensionDebt(ctx, p.ID, debt)
}

// GetComprehensionDebt returns current Dark Factory comprehension debt for a project.
func (f *Factory) GetComprehensionDebt(ctx context.Context, projectID string) (*ComprehensionDebt, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	return f.ext.GetComprehensionDebt(ctx, projectID)
}

// AcknowledgeComprehensionDebt resets unreviewed Dark Factory debt counters after a human audit.
func (f *Factory) AcknowledgeComprehensionDebt(ctx context.Context, projectID string) (*ComprehensionDebt, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	debt := &ComprehensionDebt{
		LastAuditedAt: f.now(),
		WarningActive: false,
	}
	if err := f.ext.PutComprehensionDebt(ctx, projectID, debt); err != nil {
		return nil, err
	}
	return debt, nil
}
