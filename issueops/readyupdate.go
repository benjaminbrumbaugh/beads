package issueops

import (
	"context"
	"errors"
)

// ErrNotReady means the current issue failed ready-update admission.
var ErrNotReady = errors.New("issue is not ready for update")

// ReadyUpdateRequest updates exactly IssueID at ExpectedVersion, only while it
// is unassigned, non-ephemeral, unblocked, and not deferred into the future.
// Closed, in_progress and deferred statuses are excluded; all other raw statuses
// are eligible (including custom statuses). Deferred status requires a recorded
// wake even after its date. Exclusions are exact, supplied by the caller.
// Admission judges the pre-patch state. Patch retains ordinary update semantics;
// this operation never implicitly claims work or creates a lease.
type ReadyUpdateRequest struct {
	Actor           string
	IssueID         string
	ExpectedVersion int64
	Patch           IssuePatch
	ExcludeTypes    []string
	ExcludeLabels   []string
}

// ReadyUpdateApplier is an optional, fully acknowledged BatchApplier extension.
// There is no read-then-write, claim, or raw transaction fallback.
type ReadyUpdateApplier interface {
	BatchApplier
	ApplyReadyUpdate(context.Context, ReadyUpdateRequest) (ApplyBatchResult, error)
}

func ApplyReadyUpdate(ctx context.Context, role BatchApplier, request ReadyUpdateRequest) (ApplyBatchResult, error) {
	ready, ok := role.(ReadyUpdateApplier)
	if !ok {
		return ApplyBatchResult{}, &ErrUnsupported{Op: "ApplyReadyUpdate", Backend: "BatchApplier"}
	}
	return ready.ApplyReadyUpdate(ctx, request)
}
