package policy

import (
	"slices"
	"testing"
)

func TestMergePermit(t *testing.T) {
	good := ReceiptState{Present: true, Verdict: "pass", Verified: true}
	ok := func(mut func(*MergeContext)) MergeContext {
		c := MergeContext{Tier: TierT1, AutoMergeMaxTier: TierT2, Receipt: good, RulesHash: "h"}
		if mut != nil {
			mut(&c)
		}
		return c
	}
	cases := []struct {
		name  string
		ctx   MergeContext
		out   Outcome
		slot  string
		codes []string
	}{
		{"t0 permit", ok(func(c *MergeContext) { c.Tier = TierT0 }), Permit, "", nil},
		{"t1 permit", ok(nil), Permit, "", nil},
		{"t2 at max permit", ok(func(c *MergeContext) { c.Tier = TierT2 }), Permit, "", nil},
		{"t3 defers to a code owner", ok(func(c *MergeContext) { c.Tier = TierT3; c.AutoMergeMaxTier = TierT3 }), Defer, SlotCodeOwner, []string{MergeTierT3}},
		{"t3 below max", ok(func(c *MergeContext) { c.Tier = TierT3 }), Defer, SlotCodeOwner, []string{MergeTierT3}},
		{"above max defers (demotion)", ok(func(c *MergeContext) { c.Tier = TierT2; c.AutoMergeMaxTier = TierT1 }), Defer, SlotPerson, []string{MergeTierAboveMax}},
		{"max none", ok(func(c *MergeContext) { c.Tier = TierT0; c.AutoMergeMaxTier = TierNone }), Defer, SlotPerson, []string{MergeTierAboveMax}},
		{"manual assertions", ok(func(c *MergeContext) { c.ManualAssertionsOpen = 2 }), Defer, SlotManualAssertions, []string{MergeManualAssertions}},
		{"t3 and manual", ok(func(c *MergeContext) { c.Tier = TierT3; c.ManualAssertionsOpen = 1 }), Defer, SlotCodeOwner, []string{MergeTierT3, MergeManualAssertions}},
		{"no receipt", ok(func(c *MergeContext) { c.Receipt = ReceiptState{} }), Deny, "", []string{MergeReceiptMissing}},
		{"failing receipt", ok(func(c *MergeContext) { c.Receipt.Verdict = "fail" }), Deny, "", []string{MergeReceiptNotPass}},
		{"unverified", ok(func(c *MergeContext) { c.Receipt.Verified = false }), Deny, "", []string{MergeReceiptUnverified}},
		{"stale", ok(func(c *MergeContext) { c.Receipt.Stale = true }), Deny, "", []string{MergeReceiptStale}},
		{"every receipt failure", ok(func(c *MergeContext) { c.Receipt = ReceiptState{Present: true, Verdict: "error", Stale: true} }), Deny, "", []string{MergeReceiptNotPass, MergeReceiptUnverified, MergeReceiptStale}},
		{"hold denies, never defers", ok(func(c *MergeContext) { c.Tier = TierT3; c.Holds = []string{"wait for legal"} }), Deny, "", []string{MergeHold}},
		{"two holds", ok(func(c *MergeContext) { c.Holds = []string{"a", "b"} }), Deny, "", []string{MergeHold, MergeHold}},
		{"changes requested", ok(func(c *MergeContext) { c.ChangesRequested = true }), Deny, "", []string{MergeChangesRequested}},
		{"objection", ok(func(c *MergeContext) { c.Objections = 1 }), Deny, "", []string{MergeObjection}},
		{"blocking thread", ok(func(c *MergeContext) { c.BlockingThreads = 3 }), Deny, "", []string{MergeBlockingThread}},
		{"open escalation", ok(func(c *MergeContext) { c.OpenEscalations = 1 }), Deny, "", []string{MergeOpenEscalation}},
		{"main red", ok(func(c *MergeContext) { c.MainRed = true }), Deny, "", []string{MergeMainRed}},
		{"main red fix-main", ok(func(c *MergeContext) { c.MainRed = true; c.FixMain = true }), Permit, "", nil},
		{"main red test-only", ok(func(c *MergeContext) { c.MainRed = true; c.TestOnly = true }), Permit, "", nil},
		{"paused", ok(func(c *MergeContext) { c.ProjectPaused = true }), Deny, "", []string{MergeProjectPaused}},
		{"revert blocked", ok(func(c *MergeContext) { c.RevertBlocked = true }), Deny, "", []string{MergeRevertBlocked}},
		{"bad tier", ok(func(c *MergeContext) { c.Tier = Tier(7) }), Deny, "", []string{MergeTierInvalid}},
		{"tier none is not a work tier", ok(func(c *MergeContext) { c.Tier = TierNone }), Deny, "", []string{MergeTierInvalid}},
		{"everything at once names everything", ok(func(c *MergeContext) {
			c.Receipt = ReceiptState{}
			c.Holds = []string{"h"}
			c.ChangesRequested = true
			c.Objections, c.BlockingThreads, c.OpenEscalations = 1, 1, 1
			c.MainRed, c.ProjectPaused, c.RevertBlocked = true, true, true
			c.Tier = TierT3
		}), Deny, "", []string{MergeReceiptMissing, MergeHold, MergeChangesRequested, MergeObjection, MergeBlockingThread, MergeOpenEscalation, MergeMainRed, MergeProjectPaused, MergeRevertBlocked}},
	}
	for _, c := range cases {
		d := MergePermit(c.ctx)
		if d.Outcome != c.out || d.Slot != c.slot || !slices.Equal(d.Codes(), c.codes) {
			t.Errorf("%s: got %s slot=%q codes=%v, want %s slot=%q codes=%v", c.name, d.Outcome, d.Slot, d.Codes(), c.out, c.slot, c.codes)
		}
		if d.RulesHash != "h" {
			t.Errorf("%s: rules hash not stamped", c.name)
		}
		for _, m := range d.Mismatches {
			if m.Detail == "" {
				t.Errorf("%s: %s has no detail", c.name, m.Code)
			}
		}
	}
}
