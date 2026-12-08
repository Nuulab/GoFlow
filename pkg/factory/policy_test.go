package factory

import (
	"errors"
	"slices"
	"testing"
)

func TestDecideMerge(t *testing.T) {
	head := "8d41e07c2b9a6f5e4d3c2b1a0f9e8d7c6b5a4f3e"
	pass := &Receipt{ID: "r1", HeadSHA: head, Verdict: VerdictPass}
	fail := &Receipt{ID: "r2", HeadSHA: head, Verdict: VerdictFail}
	approved := &Approval{ID: "a1", Status: ApprovalApproved, DecidedBy: "alice", ReceiptID: "r1", HeadSHA: head}

	cases := []struct {
		name     string
		in       MergeInput
		decision Decision
		permit   bool
		mismatch string
	}{
		{"t0 auto", MergeInput{Tier: TierT0, HeadSHA: head, Receipt: pass}, DecisionAutoMerge, true, ""},
		{"t1 auto", MergeInput{Tier: TierT1, HeadSHA: head, Receipt: pass}, DecisionAutoMerge, true, ""},
		{"t2 auto", MergeInput{Tier: TierT2, HeadSHA: head, Receipt: pass}, DecisionAutoMerge, true, ""},
		{"t3 waits", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass}, DecisionNeedsApproval, false, ""},
		{"t3 approved", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass, Approval: approved}, DecisionNeedsApproval, true, ""},
		{"t3 pending approval", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass,
			Approval: &Approval{Status: ApprovalPending, ReceiptID: "r1", HeadSHA: head}}, DecisionNeedsApproval, false, ""},
		{"t3 approval of another receipt", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass,
			Approval: &Approval{Status: ApprovalApproved, DecidedBy: "alice", ReceiptID: "r0", HeadSHA: head}}, DecisionNeedsApproval, false, ""},
		{"t3 approval without a person", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass,
			Approval: &Approval{Status: ApprovalApproved, ReceiptID: "r1", HeadSHA: head}}, DecisionNeedsApproval, false, ""},
		{"t3 cancelled approval", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass,
			Approval: &Approval{Status: ApprovalCancelled, ReceiptID: "r1", HeadSHA: head}}, DecisionNeedsApproval, false, ""},
		{"t3 rejected", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: pass,
			Approval: &Approval{Status: ApprovalRejected, DecidedBy: "bob", ReceiptID: "r1", HeadSHA: head}}, DecisionBlocked, false, MismatchReviewRejected},
		{"tier above project max", MergeInput{Tier: TierT2, AutoMergeTiers: []RiskTier{TierT0, TierT1}, HeadSHA: head, Receipt: pass}, DecisionNeedsApproval, false, MismatchTierAboveMax},
		{"no auto tiers at all", MergeInput{Tier: TierT0, AutoMergeTiers: []RiskTier{}, HeadSHA: head, Receipt: pass}, DecisionNeedsApproval, false, MismatchTierAboveMax},
		{"no receipt", MergeInput{Tier: TierT0, HeadSHA: head}, DecisionBlocked, false, MismatchReceiptMissing},
		{"failing receipt", MergeInput{Tier: TierT0, HeadSHA: head, Receipt: fail}, DecisionBlocked, false, MismatchReceiptNotPass},
		{"failing receipt t3 approved", MergeInput{Tier: TierT3, HeadSHA: head, Receipt: fail, Approval: approved}, DecisionBlocked, false, MismatchReceiptNotPass},
		{"stale receipt", MergeInput{Tier: TierT1, HeadSHA: "ffff", Receipt: pass}, DecisionBlocked, false, MismatchReceiptStale},
		{"unverified receipt", MergeInput{Tier: TierT1, HeadSHA: head, Receipt: pass, ReceiptErr: errors.New("bad signature")}, DecisionBlocked, false, MismatchReceiptUnverified},
		{"bad tier", MergeInput{Tier: "t9", HeadSHA: head, Receipt: pass}, DecisionBlocked, false, MismatchTierInvalid},
		{"upper-case tier is not a tier", MergeInput{Tier: "T1", HeadSHA: head, Receipt: pass}, DecisionBlocked, false, MismatchTierInvalid},
		{"t2 in a non-prefix tier set", MergeInput{Tier: TierT2, AutoMergeTiers: []RiskTier{TierT0, TierT2}, HeadSHA: head, Receipt: pass}, DecisionAutoMerge, true, ""},
		{"t1 outside a non-prefix tier set", MergeInput{Tier: TierT1, AutoMergeTiers: []RiskTier{TierT0, TierT2}, HeadSHA: head, Receipt: pass}, DecisionNeedsApproval, false, MismatchTierAboveMax},
		{"rejected and stale both named", MergeInput{Tier: TierT3, HeadSHA: "ffff", Receipt: pass,
			Approval: &Approval{Status: ApprovalRejected, DecidedBy: "bob"}}, DecisionBlocked, false, MismatchReviewRejected},
	}
	for _, c := range cases {
		v := DecideMerge(c.in)
		if v.Decision != c.decision || v.Permit != c.permit {
			t.Errorf("%s: got %s permit=%v (%s), want %s permit=%v", c.name, v.Decision, v.Permit, v.Reason, c.decision, c.permit)
		}
		if c.mismatch != "" && !slices.Contains(v.Mismatches, c.mismatch) {
			t.Errorf("%s: mismatches %v lack %s", c.name, v.Mismatches, c.mismatch)
		}
		if v.Reason == "" {
			t.Errorf("%s: no reason recorded", c.name)
		}
	}
}
