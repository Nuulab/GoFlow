package factory

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nuulab/goflow/pkg/factory/policy"
)

// MergeInput is everything the merge decision reads. It is gathered by the
// worker; DecideMerge itself is a pure function.
type MergeInput struct {
	Tier           RiskTier
	AutoMergeTiers []RiskTier
	// HeadSHA is the mission branch's current head.
	HeadSHA string
	// Receipt is the mission's current receipt (nil when none was issued).
	Receipt *Receipt
	// ReceiptErr is the result of verifying Receipt's signature (nil = verified).
	ReceiptErr error
	// Approval is the mission's t3 approval for this receipt, if one exists.
	Approval *Approval
}

// MergeVerdict is DecideMerge's answer.
type MergeVerdict struct {
	Decision Decision
	// Permit is true only when the mission may merge now: an auto_merge, or
	// a needs_approval whose one person's approval of this exact receipt is
	// recorded.
	Permit     bool
	Reason     string
	Mismatches []string
}

// Mismatch codes.
const (
	MismatchReceiptMissing    = "receipt_missing"
	MismatchReceiptNotPass    = "receipt_not_pass"
	MismatchReceiptStale      = "receipt_stale"
	MismatchReceiptUnverified = "receipt_unverified"
	MismatchTierAboveMax      = "tier_above_max"
	MismatchReviewRejected    = "review_rejected"
	MismatchTierInvalid       = "tier_invalid"
)

// DecideMerge is the merge decision.
// It delegates to policy.MergePermit and maps the answer onto the root
// package's verdicts. Deny by default: every limit is checked and each
// failure is named.
//
//   - blocked (Deny): no receipt, a receipt that did not pass, a receipt for
//     another head (stale), a receipt whose signature does not verify, an
//     invalid tier, or a t3 review a person rejected. A failure is never
//     relabelled.
//   - needs_approval (Defer): t3 work, or a tier the project does not
//     auto-merge. It permits only once one person approved this exact
//     receipt.
//   - auto_merge (Permit): t0–t2 work within the project's auto-merge tiers.
func DecideMerge(in MergeInput) MergeVerdict {
	autoTiers := in.AutoMergeTiers
	if autoTiers == nil {
		autoTiers = DefaultAutoMergeTiers
	}
	tier, err := policy.ParseTier(string(in.Tier))
	if err != nil || !in.Tier.Valid() {
		tier = policy.Tier(math.MinInt8) // MergePermit denies it with tier_invalid
	}
	// The project's auto-merge tiers are a set, not a maximum: the head's
	// own tier is the maximum when the set holds it, else nothing merges alone.
	maxTier := policy.TierNone
	if slices.Contains(autoTiers, in.Tier) {
		maxTier = tier
	}
	ctx := policy.MergeContext{Tier: tier, AutoMergeMaxTier: maxTier}
	if r := in.Receipt; r != nil {
		ctx.Receipt = policy.ReceiptState{
			Present:  true,
			Verdict:  string(r.Verdict),
			Verified: in.ReceiptErr == nil,
			Stale:    in.HeadSHA == "" || !strings.EqualFold(r.HeadSHA, in.HeadSHA),
		}
	}
	ctx.ChangesRequested = in.Approval != nil && in.Approval.Status == ApprovalRejected
	d := policy.MergePermit(ctx)

	switch d.Outcome {
	case policy.Deny:
		var deny, reasons []string
		for _, m := range d.Mismatches {
			code, reason := denyReason(m.Code, in)
			deny = append(deny, code)
			reasons = append(reasons, reason)
		}
		return MergeVerdict{Decision: DecisionBlocked, Reason: strings.Join(reasons, "; "), Mismatches: deny}
	case policy.Permit:
		return MergeVerdict{
			Decision: DecisionAutoMerge, Permit: true,
			Reason: fmt.Sprintf("%s work with a passing, verified receipt for head %s merges on the receipt", in.Tier, short(in.HeadSHA)),
		}
	}

	var mismatches []string
	why := "t3 work needs one person's review of the receipt and the diff"
	for _, m := range d.Mismatches {
		if m.Code == policy.MergeTierAboveMax {
			mismatches = append(mismatches, MismatchTierAboveMax)
			why = fmt.Sprintf("%s is above the project's auto-merge tiers; one person reviews the receipt and the diff", in.Tier)
		}
	}
	if a := in.Approval; a != nil && a.Status == ApprovalApproved && a.DecidedBy != "" &&
		a.ReceiptID == in.Receipt.ID && strings.EqualFold(a.HeadSHA, in.HeadSHA) {
		return MergeVerdict{
			Decision: DecisionNeedsApproval, Permit: true, Mismatches: mismatches,
			Reason: fmt.Sprintf("%s; approved by %s for receipt %s at head %s", why, a.DecidedBy, a.ReceiptID, short(a.HeadSHA)),
		}
	}
	return MergeVerdict{Decision: DecisionNeedsApproval, Reason: why, Mismatches: mismatches}
}

// denyReason maps a policy mismatch onto the root code and its sentence.
func denyReason(code string, in MergeInput) (string, string) {
	switch code {
	case policy.MergeReceiptMissing:
		return MismatchReceiptMissing, "no QA receipt was issued"
	case policy.MergeReceiptUnverified:
		return MismatchReceiptUnverified, "the receipt does not verify: " + in.ReceiptErr.Error()
	case policy.MergeReceiptNotPass:
		return MismatchReceiptNotPass, "the receipt's verdict is " + string(in.Receipt.Verdict)
	case policy.MergeReceiptStale:
		return MismatchReceiptStale, fmt.Sprintf("the receipt is for %s but the head is %s", short(in.Receipt.HeadSHA), short(in.HeadSHA))
	case policy.MergeTierInvalid:
		return MismatchTierInvalid, fmt.Sprintf("risk tier %q is not t0–t3", in.Tier)
	case policy.MergeChangesRequested:
		r := "the t3 review was rejected"
		if a := in.Approval; a != nil {
			if a.DecidedBy != "" {
				r += " by " + a.DecidedBy
			}
			if a.Comment != "" {
				r += ": " + a.Comment
			}
		}
		return MismatchReviewRejected, r
	}
	return code, code
}
