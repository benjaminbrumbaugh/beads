package issueops

import "context"

// SelectiveCloseRequest patches metadata and closes exactly IssueID in one
// transaction, guarded by its lifecycle RowVersion. Open children are allowed
// and are never closed by this operation. The historical live-direct-blocker
// predicate still applies; this is not a general readiness assertion.
// No Force option is offered. Existing CloseItem and ApplyBatch are unchanged.
type SelectiveCloseRequest struct {
	Actor           string
	IssueID         string
	ExpectedVersion int64
	Metadata        MetadataPatch
	Reason          string
	Session         string
}

// SelectiveCloseApplier is an optional extension on the actual BatchApplier
// role. Implementations must acknowledge the complete operation; consumers must
// not emulate it with Force, a pre-read, or a raw-transaction fallback.
type SelectiveCloseApplier interface {
	BatchApplier
	ApplySelectiveClose(context.Context, SelectiveCloseRequest) (ApplyBatchResult, error)
}

// ApplySelectiveClose fails before calling an old backend's ApplyBatch when the
// optional operation is absent. Typed refusal is preferable to weaker semantics.
func ApplySelectiveClose(ctx context.Context, role BatchApplier, request SelectiveCloseRequest) (ApplyBatchResult, error) {
	selective, ok := role.(SelectiveCloseApplier)
	if !ok {
		return ApplyBatchResult{}, &ErrUnsupported{Op: "ApplySelectiveClose", Backend: "BatchApplier"}
	}
	return selective.ApplySelectiveClose(ctx, request)
}
