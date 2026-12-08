package factory

import (
	"errors"
	"fmt"
)

// Actor kinds that may make a transition (person, system; agents never
// change state directly).
type ActorKind string

const (
	ActorPerson ActorKind = "person"
	ActorSystem ActorKind = "system"
)

// Errors returned by the factory. HTTP handlers map them to status codes.
var (
	ErrNotFound          = errors.New("not_found")
	ErrInvalidTransition = errors.New("invalid_transition") // 409
	ErrForbidden         = errors.New("forbidden")          // 403
	ErrValidation        = errors.New("invalid_request")    // 400
	ErrConflict          = errors.New("conflict")           // 409
)

func errorf(kind error, format string, args ...any) error {
	return fmt.Errorf("%w: %s", kind, fmt.Sprintf(format, args...))
}

type transition[S comparable] struct {
	from, to S
	actors   []ActorKind
}

func p() []ActorKind  { return []ActorKind{ActorPerson} }
func s() []ActorKind  { return []ActorKind{ActorSystem} }
func ps() []ActorKind { return []ActorKind{ActorPerson, ActorSystem} }

// workOrderTransitions is the work_order.status machine, restricted to the
// MVP's statuses. "uat", "plan_review" and "split" are out
// of scope: a merge completes the work order.
var workOrderTransitions = []transition[WorkOrderStatus]{
	{WONew, WOApproved, p()},
	{WONew, WOReady, p()},
	{WOApproved, WONew, p()},
	{WOApproved, WOReady, ps()},
	{WOReady, WOApproved, p()},
	// Plan (start): a person presses it, on work assigned to the factory.
	{WOApproved, WOPlanning, p()},
	{WOReady, WOPlanning, p()},
	// The mission moves the work order.
	{WOPlanning, WOInMission, s()},
	{WOInMission, WOPlanning, s()}, // a retried mission re-plans
	{WOInReview, WOPlanning, s()},  // a mission blocked after its review is retried
	{WOInMission, WOInReview, s()},
	{WOInReview, WOInMission, s()}, // t3 review requested changes
	{WOInMission, WODone, s()},     // merged without waiting in review
	{WOInReview, WODone, s()},      // merged after the t3 review
	// A cancelled mission returns its work order to ready.
	{WOPlanning, WOReady, s()},
	{WOInMission, WOReady, s()},
	{WOInReview, WOReady, s()},
	{WOBlocked, WOReady, s()},
	// Blocking: any active status, by the system or a person with a reason.
	{WONew, WOBlocked, ps()},
	{WOApproved, WOBlocked, ps()},
	{WOReady, WOBlocked, ps()},
	{WOPlanning, WOBlocked, ps()},
	{WOInMission, WOBlocked, ps()},
	{WOInReview, WOBlocked, ps()},
	// Cancelling and reopening: a person only.
	{WONew, WOCancelled, p()},
	{WOApproved, WOCancelled, p()},
	{WOReady, WOCancelled, p()},
	{WOBlocked, WOCancelled, p()},
	{WOCancelled, WONew, p()},
}

// missionTransitions is the mission.status machine, restricted to the MVP's
// statuses. Plan approval (awaiting_plan_approval,
// approved) and UAT/release (in_uat, released) are out of scope.
var missionTransitions = []transition[MissionStatus]{
	{MissionDraft, MissionPlanning, s()},
	{MissionDraft, MissionInProgress, s()},
	{MissionPlanning, MissionInProgress, s()},
	{MissionInProgress, MissionMergeQueued, s()},    // receipt pass, decision permit
	{MissionInProgress, MissionAwaitingReview, s()}, // receipt pass, decision defer (t3)
	{MissionAwaitingReview, MissionMergeQueued, s()},
	{MissionAwaitingReview, MissionChangesRequested, ps()},
	{MissionChangesRequested, MissionInProgress, ps()},
	{MissionMergeQueued, MissionMerged, s()},
	// Blocking: the worker (retries exhausted, a deny, a refused merge).
	{MissionDraft, MissionBlocked, s()},
	{MissionPlanning, MissionBlocked, s()},
	{MissionInProgress, MissionBlocked, s()},
	{MissionAwaitingReview, MissionBlocked, ps()},
	{MissionMergeQueued, MissionBlocked, s()},
	{MissionChangesRequested, MissionBlocked, s()},
	// A person resolves a blocked mission (retry): it re-plans.
	{MissionBlocked, MissionPlanning, p()},
	// Cancelling: a person, from anything not merged.
	{MissionDraft, MissionCancelled, p()},
	{MissionPlanning, MissionCancelled, p()},
	{MissionInProgress, MissionCancelled, p()},
	{MissionAwaitingReview, MissionCancelled, p()},
	{MissionMergeQueued, MissionCancelled, p()},
	{MissionChangesRequested, MissionCancelled, p()},
	{MissionBlocked, MissionCancelled, p()},
}

func checkTransition[S comparable](machine string, table []transition[S], from, to S, actor ActorKind) error {
	found := false
	for _, t := range table {
		if t.from != from || t.to != to {
			continue
		}
		found = true
		for _, a := range t.actors {
			if a == actor {
				return nil
			}
		}
	}
	if found {
		return errorf(ErrForbidden, "%s %v → %v is not allowed for actor %s", machine, from, to, actor)
	}
	return errorf(ErrInvalidTransition, "%s %v → %v", machine, from, to)
}

// CheckWorkOrderTransition reports whether actor may move a work order from
// one status to another: nil, or an error wrapping ErrInvalidTransition (the
// pair is not in the table) or ErrForbidden (the actor may not make it).
//
// Leaving blocked is not in the table: a blocked work order returns to the
// status it was blocked from (see moveWorkOrder).
func CheckWorkOrderTransition(from, to WorkOrderStatus, actor ActorKind) error {
	return checkTransition("work_order", workOrderTransitions, from, to, actor)
}

// CheckMissionTransition is CheckWorkOrderTransition for missions.
func CheckMissionTransition(from, to MissionStatus, actor ActorKind) error {
	return checkTransition("mission", missionTransitions, from, to, actor)
}

func validWorkOrderStatus(s WorkOrderStatus) bool {
	switch s {
	case WONew, WOApproved, WOReady, WOPlanning, WOInMission, WOInReview, WODone, WOBlocked, WOCancelled:
		return true
	}
	return false
}

func validMissionStatus(s MissionStatus) bool {
	switch s {
	case MissionDraft, MissionPlanning, MissionInProgress, MissionAwaitingReview, MissionChangesRequested,
		MissionMergeQueued, MissionMerged, MissionBlocked, MissionCancelled:
		return true
	}
	return false
}

// moveWorkOrder applies a transition to wo in place. Moving out of blocked
// goes back to blocked_from_status (blocked remembers the status it was
// blocked from); a system move out of blocked to another target
// unblocks first, then moves on when the table allows it.
func moveWorkOrder(wo *WorkOrder, to WorkOrderStatus, actor ActorKind, reason string) error {
	if wo.Status == to {
		if to == WOBlocked && reason != "" {
			wo.BlockedReason = reason
		}
		return nil
	}
	from := wo.Status
	if from == WOBlocked && to != WOCancelled && !(to == WOReady && actor == ActorSystem) {
		back := wo.BlockedFromStatus
		if back == "" {
			back = WOApproved
		}
		if to != back {
			if actor != ActorSystem {
				return errorf(ErrInvalidTransition, "work_order blocked → %s: a blocked work order returns to %s", to, back)
			}
			// System: unblock to the remembered status, then move on.
			if err := checkTransition("work_order", workOrderTransitions, back, to, actor); err != nil {
				return err
			}
		}
		wo.Status = to
		wo.BlockedReason, wo.BlockedFromStatus = "", ""
		return nil
	}
	if err := CheckWorkOrderTransition(from, to, actor); err != nil {
		return err
	}
	if to == WOBlocked {
		if reason == "" {
			return errorf(ErrValidation, "blocking a work order needs a reason")
		}
		wo.BlockedFromStatus, wo.BlockedReason = from, reason
	} else {
		wo.BlockedFromStatus, wo.BlockedReason = "", ""
	}
	wo.Status = to
	return nil
}

// moveMission applies a transition to m in place.
func moveMission(m *Mission, to MissionStatus, actor ActorKind, reason string) error {
	if m.Status == to {
		return nil
	}
	if err := CheckMissionTransition(m.Status, to, actor); err != nil {
		return err
	}
	if to == MissionBlocked {
		if reason == "" {
			reason = "other"
		}
		m.BlockedFromStatus, m.BlockedReason = m.Status, reason
	} else if to != MissionCancelled {
		m.BlockedFromStatus, m.BlockedReason = "", ""
	} else if reason != "" {
		m.BlockedReason = reason
	}
	m.Status = to
	return nil
}

// workOrderStatusFor maps a mission status to the work order status it
// implies (the mission moves its work order).
func workOrderStatusFor(ms MissionStatus) WorkOrderStatus {
	switch ms {
	case MissionDraft, MissionPlanning:
		return WOPlanning
	case MissionInProgress, MissionMergeQueued, MissionChangesRequested:
		return WOInMission
	case MissionAwaitingReview:
		return WOInReview
	case MissionMerged:
		return WODone
	case MissionBlocked:
		return WOBlocked
	case MissionCancelled:
		return WOReady
	}
	return ""
}
