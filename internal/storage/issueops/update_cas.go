package issueops

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/steveyegge/beads/internal/storage"
)

// CheckExpectedFieldsInTx reads the current assignee and status for id and
// returns ErrAssigneeMismatch/ErrStatusMismatch (wrapped with actual vs
// expected) when a non-nil guard differs — the semantic-field compare-and-swap
// behind `bd update --if-assignee/--if-status` (bd-wsqvw). A non-nil pointer to
// "" is a real guard meaning "expected unassigned"; nil disables that check.
// Routes to the issues or wisps table. Returns ErrNotFound when the row is
// absent.
//
// The CAS has the same two limbs as CheckVersionInTx: this read-side check
// refuses a writer that committed before the caller's transaction began, and a
// writer that commits DURING the transaction collides at commit time on the
// row_lock cell (every mutating path rewrites row_lock), which the caller's
// retry loop replays — the replayed attempt re-reads here and refuses.
// Together they close the read-then-write window.
//
// The assignee guard compares under actorMatches, not verbatim ==, so two
// spellings of the same identity (ga-wzl83) don't false-mismatch — the same
// fix already shipped for UnclaimIssueInTx's SQL-CAS predicate and
// AuthorizeAssigneeTransferWithPools; this was the third, previously-split
// verbatim-comparison surface (ga-5ksp5, gate review on #5439).
//
//nolint:gosec // G201: table name comes from WispTableRouting (hardcoded constants)
func CheckExpectedFieldsInTx(ctx context.Context, tx DBTX, id string, expectedAssignee, expectedStatus *string) error {
	if expectedAssignee == nil && expectedStatus == nil {
		return nil
	}
	isWisp := IsActiveWispInTx(ctx, tx, id)
	issueTable, _, _, _ := WispTableRouting(isWisp)

	var assignee sql.NullString
	var status string
	err := tx.QueryRowContext(ctx,
		fmt.Sprintf("SELECT assignee, status FROM %s WHERE id = ?", issueTable), id,
	).Scan(&assignee, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: issue %s", storage.ErrNotFound, id)
	}
	if err != nil {
		return fmt.Errorf("failed to read assignee/status for %s: %w", id, err)
	}
	if expectedAssignee != nil && !actorMatches(assignee.String, *expectedAssignee) {
		return fmt.Errorf("%w: %s is held by %q, expected %q", storage.ErrAssigneeMismatch, id, assignee.String, *expectedAssignee)
	}
	if expectedStatus != nil && status != *expectedStatus {
		return fmt.Errorf("%w: %s has status %q, expected %q", storage.ErrStatusMismatch, id, status, *expectedStatus)
	}
	return nil
}

// CheckReadyInTx verifies the ready-work predicate in the caller's mutation
// transaction. It routes to the active issue plane and therefore closes the
// read-then-write window for a guarded admission update.
//
//nolint:gosec // G201: table name comes from WispTableRouting (hardcoded constants)
func CheckReadyInTx(ctx context.Context, tx DBTX, id string) error {
	isWisp := IsActiveWispInTx(ctx, tx, id)
	issueTable, _, _, _ := WispTableRouting(isWisp)
	var ready int
	err := tx.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT COUNT(*) FROM %s
		WHERE id = ? AND status = 'open'
		  AND COALESCE(assignee, '') = ''
		  AND COALESCE(is_blocked, FALSE) = FALSE
		  AND (defer_until IS NULL OR defer_until <= ?)
	`, issueTable), id, time.Now().UTC()).Scan(&ready)
	if err != nil {
		return fmt.Errorf("checking ready state for %s: %w", id, err)
	}
	if ready != 1 {
		return fmt.Errorf("%w: issue %s", storage.ErrNotReady, id)
	}
	return nil
}
