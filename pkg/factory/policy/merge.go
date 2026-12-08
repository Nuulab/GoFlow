package policy

import "fmt"

// ReceiptState is what the caller learned about the head's receipt.
type ReceiptState struct {
	// Present is false when no receipt was issued for the subject.
	Present bool
	// Verdict is the receipt's verdict ("pass", "fail", ...).
	Verdict string
	// Verified is true when the receipt's signature verified with a
	// trusted key.
	Verified bool
	// Stale is true when the receipt is for another head than the
	// current one.
	Stale bool
}

// MergeContext is everything the merge decision reads. The caller gathers
// it; MergePermit itself is pure.
type MergeContext struct {
	// Tier is the head's risk tier.
	Tier Tier
	// AutoMergeMaxTier is the highest tier that merges on its receipt alone
	// (the project's auto_merge_max_tier); TierNone merges nothing alone.
	AutoMergeMaxTier Tier
	Receipt          ReceiptState
	// Holds are the reasons of the merge holds on the subject. A hold
	// always denies; it never defers.
	Holds []string
	// ChangesRequested is a person's standing request for changes.
	ChangesRequested bool
	// Objections, BlockingThreads and OpenEscalations count the standing ones.
	Objections      int
	BlockingThreads int
	OpenEscalations int
	// MainRed is a failing main branch. It does not deny the Fix-main
	// mission or a test-only change.
	MainRed  bool
	FixMain  bool
	TestOnly bool
	// ProjectPaused stops every merge.
	ProjectPaused bool
	// RevertBlocked is a revert of the change that would not apply.
	RevertBlocked bool
	// ManualAssertionsOpen counts unticked manual assertions; they defer
	// to a person.
	ManualAssertionsOpen int
	// RulesHash is stamped on the decision.
	RulesHash string
}

// Merge mismatch codes. The deny codes are conditions; the defer codes say
// why a person decides.
const (
	MergeReceiptMissing    = "receipt_missing"
	MergeReceiptNotPass    = "receipt_not_pass"
	MergeReceiptUnverified = "receipt_unverified"
	MergeReceiptStale      = "receipt_stale"
	MergeHold              = "merge_hold"
	MergeChangesRequested  = "changes_requested"
	MergeObjection         = "objection"
	MergeBlockingThread    = "blocking_thread"
	MergeOpenEscalation    = "open_escalation"
	MergeMainRed           = "main_red"
	MergeProjectPaused     = "project_paused"
	MergeRevertBlocked     = "revert_blocked"
	MergeTierInvalid       = "tier_invalid"

	MergeTierT3            = "tier_t3"
	MergeTierAboveMax      = "tier_above_max"
	MergeManualAssertions  = "manual_assertions"
	SlotCodeOwner          = "code_owner"
	SlotPerson             = "person"
	SlotManualAssertions   = "manual_assertions"
	defaultMergeRuleIDHint = "merge_permit"
)

// MergePermit is the merge decision for one head:
//
//   - Deny{Mismatches} names every failed limit: no receipt, a receipt
//     that did not pass, did not verify or is stale, a merge hold, a
//     person's requested changes, an objection, a blocking thread, an open
//     escalation, red main (unless Fix-main or test-only), a paused
//     project, a revert that would not apply, an invalid tier.
//   - Defer{Slot} hands the merge to a person: t3 work (code_owner), a
//     tier above AutoMergeMaxTier (person), unticked manual assertions
//     (manual_assertions). Mismatches lists every reason it defers.
//   - Permit otherwise: a verified, unstale pass at or below the
//     auto-merge tier with nothing standing in the way.
func MergePermit(ctx MergeContext) Decision {
	var deny []Mismatch
	add := func(code, detail string) { deny = append(deny, Mismatch{Code: code, Detail: detail}) }
	if !ctx.Receipt.Present {
		add(MergeReceiptMissing, "no receipt was issued")
	} else {
		if ctx.Receipt.Verdict != "pass" {
			add(MergeReceiptNotPass, fmt.Sprintf("the verdict is %q", ctx.Receipt.Verdict))
		}
		if !ctx.Receipt.Verified {
			add(MergeReceiptUnverified, "the receipt's signature did not verify")
		}
		if ctx.Receipt.Stale {
			add(MergeReceiptStale, "the receipt is for another head")
		}
	}
	for _, h := range ctx.Holds {
		add(MergeHold, h)
	}
	if ctx.ChangesRequested {
		add(MergeChangesRequested, "a person requested changes")
	}
	if ctx.Objections > 0 {
		add(MergeObjection, fmt.Sprintf("%d standing", ctx.Objections))
	}
	if ctx.BlockingThreads > 0 {
		add(MergeBlockingThread, fmt.Sprintf("%d open", ctx.BlockingThreads))
	}
	if ctx.OpenEscalations > 0 {
		add(MergeOpenEscalation, fmt.Sprintf("%d open", ctx.OpenEscalations))
	}
	if ctx.MainRed && !ctx.FixMain && !ctx.TestOnly {
		add(MergeMainRed, "main is failing")
	}
	if ctx.ProjectPaused {
		add(MergeProjectPaused, "the project is paused")
	}
	if ctx.RevertBlocked {
		add(MergeRevertBlocked, "a revert of this change would not apply")
	}
	if !ctx.Tier.Valid() || ctx.Tier == TierNone {
		add(MergeTierInvalid, fmt.Sprintf("tier %s", ctx.Tier))
	}
	if len(deny) > 0 {
		return Decision{Outcome: Deny, Mismatches: deny, RulesHash: ctx.RulesHash}
	}

	var defers []Mismatch
	slot := ""
	deferTo := func(s, code, detail string) {
		if slot == "" {
			slot = s
		}
		defers = append(defers, Mismatch{Code: code, Detail: detail})
	}
	if ctx.Tier == TierT3 {
		deferTo(SlotCodeOwner, MergeTierT3, "t3 work needs a code owner's review")
	} else if ctx.Tier > ctx.AutoMergeMaxTier {
		deferTo(SlotPerson, MergeTierAboveMax, fmt.Sprintf("%s is above the auto-merge tier %s", ctx.Tier, ctx.AutoMergeMaxTier))
	}
	if ctx.ManualAssertionsOpen > 0 {
		deferTo(SlotManualAssertions, MergeManualAssertions, fmt.Sprintf("%d unticked", ctx.ManualAssertionsOpen))
	}
	if len(defers) > 0 {
		return Decision{Outcome: Defer, Slot: slot, Mismatches: defers, RulesHash: ctx.RulesHash}
	}
	return Decision{Outcome: Permit, Rule: defaultMergeRuleIDHint, RulesHash: ctx.RulesHash}
}
