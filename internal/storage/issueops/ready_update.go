package issueops

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/steveyegge/beads/internal/types"
	publicops "github.com/steveyegge/beads/issueops"
)

// AdmitReadyUpdateInTx is a transaction leaf, shared by the SQL executor and
// the independent domain repository. Join graph writers before observing the
// predicate; labels join the same existing coordination cells.
func AdmitReadyUpdateInTx(ctx context.Context, tx DBTX, in publicops.ReadyUpdateRequest) error {
	if err := CoordinateBlockedTargetsInTx(ctx, tx, []string{in.IssueID}, nil); err != nil {
		return err
	}
	issue, err := GetIssueInTx(ctx, tx, in.IssueID)
	if err != nil {
		return err
	}
	if issue.RowVersion != in.ExpectedVersion {
		return fmt.Errorf("%w: expected %d, got %d", publicops.ErrVersionMismatch, in.ExpectedVersion, issue.RowVersion)
	}
	if issue.Ephemeral || issue.Assignee != "" || issue.Status == types.StatusClosed || issue.Status == types.StatusInProgress || issue.Status == types.StatusDeferred ||
		issue.DeferUntil != nil && issue.DeferUntil.After(time.Now().UTC()) || slices.Contains(in.ExcludeTypes, string(issue.IssueType)) {
		return fmt.Errorf("%w: %s", publicops.ErrNotReady, in.IssueID)
	}
	for _, label := range issue.Labels {
		if slices.Contains(in.ExcludeLabels, label) {
			return fmt.Errorf("%w: %s", publicops.ErrNotReady, in.IssueID)
		}
	}
	blocked, _, err := IsBlockedInTx(ctx, tx, in.IssueID)
	if err != nil {
		return err
	}
	if blocked {
		return fmt.Errorf("%w: %s", publicops.ErrNotReady, in.IssueID)
	}
	return nil
}
