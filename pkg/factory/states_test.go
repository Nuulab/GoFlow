package factory

import (
	"errors"
	"testing"
)

func TestWorkOrderTransitions(t *testing.T) {
	cases := []struct {
		from, to WorkOrderStatus
		actor    ActorKind
		want     error
	}{
		{WONew, WOApproved, ActorPerson, nil},
		{WOApproved, WOReady, ActorSystem, nil},
		{WOReady, WOPlanning, ActorPerson, nil},
		{WOApproved, WOPlanning, ActorPerson, nil},
		{WOPlanning, WOInMission, ActorSystem, nil},
		{WOInMission, WOInReview, ActorSystem, nil},
		{WOInReview, WODone, ActorSystem, nil},
		{WOInMission, WODone, ActorSystem, nil},
		{WOInMission, WOReady, ActorSystem, nil},
		{WOCancelled, WONew, ActorPerson, nil},
		// Not in the table.
		{WONew, WOPlanning, ActorPerson, ErrInvalidTransition},
		{WONew, WODone, ActorPerson, ErrInvalidTransition},
		{WODone, WOReady, ActorPerson, ErrInvalidTransition},
		{WOInMission, WOCancelled, ActorPerson, ErrInvalidTransition},
		// In the table, but not for this actor.
		{WOInReview, WODone, ActorPerson, ErrForbidden},
		{WOPlanning, WOInMission, ActorPerson, ErrForbidden},
		{WOReady, WOCancelled, ActorSystem, ErrForbidden},
		{WONew, WOApproved, ActorSystem, ErrForbidden},
	}
	for _, c := range cases {
		err := CheckWorkOrderTransition(c.from, c.to, c.actor)
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s → %s by %s: got %v, want %v", c.from, c.to, c.actor, err, c.want)
		}
	}
}

func TestWorkOrderBlockedReturnsToItsStatus(t *testing.T) {
	wo := &WorkOrder{Status: WOReady}
	if err := moveWorkOrder(wo, WOBlocked, ActorPerson, ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("blocking without a reason: %v", err)
	}
	if err := moveWorkOrder(wo, WOBlocked, ActorPerson, "dependency"); err != nil {
		t.Fatal(err)
	}
	if wo.BlockedFromStatus != WOReady || wo.BlockedReason != "dependency" {
		t.Fatalf("%+v", wo)
	}
	// A person unblocks only back to the remembered status.
	if err := moveWorkOrder(wo, WOApproved, ActorPerson, ""); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("unblock elsewhere: %v", err)
	}
	if err := moveWorkOrder(wo, WOReady, ActorPerson, ""); err != nil {
		t.Fatal(err)
	}
	if wo.Status != WOReady || wo.BlockedReason != "" || wo.BlockedFromStatus != "" {
		t.Fatalf("%+v", wo)
	}

	// The system unblocks a mission's work order and moves it on.
	wo = &WorkOrder{Status: WOInMission}
	_ = moveWorkOrder(wo, WOBlocked, ActorSystem, "mission blocked")
	if err := moveWorkOrder(wo, WOPlanning, ActorSystem, ""); err != nil {
		t.Fatalf("retry re-plans: %v", err)
	}
	_ = moveWorkOrder(wo, WOBlocked, ActorSystem, "again")
	if err := moveWorkOrder(wo, WODone, ActorSystem, ""); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("blocked from planning straight to done: %v", err)
	}
	// Cancelled from blocked by a person.
	if err := moveWorkOrder(wo, WOCancelled, ActorPerson, ""); err != nil {
		t.Fatal(err)
	}
}

func TestMissionTransitions(t *testing.T) {
	ok := [][2]MissionStatus{
		{MissionDraft, MissionPlanning}, {MissionPlanning, MissionInProgress},
		{MissionInProgress, MissionMergeQueued}, {MissionInProgress, MissionAwaitingReview},
		{MissionAwaitingReview, MissionMergeQueued}, {MissionMergeQueued, MissionMerged},
		{MissionInProgress, MissionBlocked}, {MissionMergeQueued, MissionBlocked},
	}
	for _, p := range ok {
		if err := CheckMissionTransition(p[0], p[1], ActorSystem); err != nil {
			t.Errorf("%s → %s: %v", p[0], p[1], err)
		}
	}
	bad := []struct {
		from, to MissionStatus
		actor    ActorKind
		want     error
	}{
		{MissionInProgress, MissionMerged, ActorSystem, ErrInvalidTransition}, // never skips the decision
		{MissionAwaitingReview, MissionMerged, ActorSystem, ErrInvalidTransition},
		{MissionMerged, MissionCancelled, ActorPerson, ErrInvalidTransition}, // a merged mission is never cancelled
		{MissionMerged, MissionBlocked, ActorSystem, ErrInvalidTransition},
		{MissionCancelled, MissionPlanning, ActorPerson, ErrInvalidTransition},
		{MissionInProgress, MissionCancelled, ActorSystem, ErrForbidden}, // only a person cancels
		{MissionBlocked, MissionPlanning, ActorSystem, ErrForbidden},     // only a person resolves
		{MissionAwaitingReview, MissionMergeQueued, ActorPerson, ErrForbidden},
	}
	for _, c := range bad {
		if err := CheckMissionTransition(c.from, c.to, c.actor); !errors.Is(err, c.want) {
			t.Errorf("%s → %s by %s: got %v, want %v", c.from, c.to, c.actor, err, c.want)
		}
	}

	m := &Mission{Status: MissionInProgress}
	if err := moveMission(m, MissionBlocked, ActorSystem, "qa_retries_exhausted"); err != nil {
		t.Fatal(err)
	}
	if m.BlockedFromStatus != MissionInProgress || m.BlockedReason != "qa_retries_exhausted" {
		t.Fatalf("%+v", m)
	}
	if err := moveMission(m, MissionPlanning, ActorPerson, ""); err != nil {
		t.Fatal(err)
	}
	if m.BlockedReason != "" {
		t.Fatalf("reason kept after unblocking: %q", m.BlockedReason)
	}
}

func TestWorkOrderStatusForMission(t *testing.T) {
	want := map[MissionStatus]WorkOrderStatus{
		MissionDraft: WOPlanning, MissionPlanning: WOPlanning, MissionInProgress: WOInMission,
		MissionAwaitingReview: WOInReview, MissionMergeQueued: WOInMission, MissionMerged: WODone,
		MissionBlocked: WOBlocked, MissionCancelled: WOReady, MissionChangesRequested: WOInMission,
	}
	for ms, wos := range want {
		if got := workOrderStatusFor(ms); got != wos {
			t.Errorf("%s → %s, want %s", ms, got, wos)
		}
	}
}
