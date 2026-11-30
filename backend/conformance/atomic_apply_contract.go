package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/steveyegge/beads/internal/types"
	publicops "github.com/steveyegge/beads/issueops"
)

// Optional roles have separate factories: serving BatchApplier alone promises
// neither extension. Reuse its seeding/raw-read kit, not a substitute executor.
type SelectiveCloseFixture struct {
	BatchApplyFixture
	Applier publicops.SelectiveCloseApplier
}

type ReadyUpdateFixture struct {
	BatchApplyFixture
	Applier publicops.ReadyUpdateApplier
}

// RunSelectiveClosePreservesBlockersButAllowsOpenChildren checks the promoted
// ApplyBatch on this same role, rollback of metadata/version on both refusals,
// and the successful close without cascading to its open child.
func RunSelectiveClosePreservesBlockersButAllowsOpenChildren(t *testing.T, ctx context.Context, fixture SelectiveCloseFixture) {
	f := fixture.BatchApplyFixture
	id, child, blocker := f.IssuePrefix+"-sc", f.IssuePrefix+"-sc-child", f.IssuePrefix+"-sc-blocker"
	for _, row := range []string{id, child, blocker} {
		batchApplySeedIssue(t, ctx, f, row, types.StatusOpen)
	}
	_, err := fixture.Applier.ApplyBatch(ctx, publicops.ApplyBatchRequest{Actor: "contract", Items: []publicops.ApplyItem{
		batchApplyDepAdd(publicops.Ref{ID: child}, publicops.Ref{ID: id}, publicops.DepParentChild, ""),
		batchApplyDepAdd(publicops.Ref{ID: id}, publicops.Ref{ID: blocker}, publicops.DepBlocks, ""),
	}})
	if err != nil {
		t.Fatal(err)
	}
	version := batchApplyRowVersion(t, ctx, f, id)
	metadata := batchApplyColumn(t, ctx, f, "metadata", id)
	req := publicops.SelectiveCloseRequest{Actor: "contract", IssueID: id, ExpectedVersion: version,
		Reason: "done", Metadata: publicops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}}
	if _, err := fixture.Applier.ApplySelectiveClose(ctx, req); !errors.Is(err, publicops.ErrCloseBlocked) {
		t.Fatalf("live blocker: %v", err)
	}
	assertAtomicApplyUnchanged(t, ctx, f, id, version, metadata)
	batchApplyMust(t, ctx, f, publicops.ApplyBatchRequest{Actor: "contract", Items: []publicops.ApplyItem{batchApplyClose(publicops.Ref{ID: blocker})}})
	req.ExpectedVersion = version - 1
	if _, err := fixture.Applier.ApplySelectiveClose(ctx, req); !errors.Is(err, publicops.ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	assertAtomicApplyUnchanged(t, ctx, f, id, version, metadata)
	req.ExpectedVersion = version
	if _, err := fixture.Applier.ApplySelectiveClose(ctx, req); err != nil {
		t.Fatal(err)
	}
	if batchApplyColumn(t, ctx, f, "status", id) != "closed" || batchApplyColumn(t, ctx, f, "status", child) != "open" {
		t.Fatal("selective close did not close exactly its target")
	}
	if value, _ := batchApplyMetadataKey(t, ctx, f, id, "receipt"); string(value) != `"done"` {
		t.Fatalf("metadata did not land with close: %s", value)
	}
}

// RunReadyUpdateRefusesUnreadyAndStaleWithoutClaiming checks real persistence
// through both methods of the optional role. Admission judges pre-patch state.
func RunReadyUpdateRefusesUnreadyAndStaleWithoutClaiming(t *testing.T, ctx context.Context, fixture ReadyUpdateFixture) {
	f := fixture.BatchApplyFixture
	id := f.IssuePrefix + "-ru"
	batchApplySeedIssue(t, ctx, f, id, types.StatusOpen)
	_, err := fixture.Applier.ApplyBatch(ctx, publicops.ApplyBatchRequest{Actor: "contract", Items: []publicops.ApplyItem{
		batchApplyUpdate(publicops.Ref{ID: id}, publicops.IssuePatch{Assignee: publicops.Field[string]{Set: true, Value: "owner"}}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	version := batchApplyRowVersion(t, ctx, f, id)
	metadata := batchApplyColumn(t, ctx, f, "metadata", id)
	req := publicops.ReadyUpdateRequest{Actor: "contract", IssueID: id, ExpectedVersion: version,
		Patch: publicops.IssuePatch{Title: publicops.Field[string]{Set: true, Value: "updated"},
			Metadata: publicops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"ready"`)}}}}
	if _, err := fixture.Applier.ApplyReadyUpdate(ctx, req); !errors.Is(err, publicops.ErrNotReady) {
		t.Fatalf("assigned row: %v", err)
	}
	assertAtomicApplyUnchanged(t, ctx, f, id, version, metadata)
	batchApplyMust(t, ctx, f, publicops.ApplyBatchRequest{Actor: "contract", Items: []publicops.ApplyItem{
		batchApplyUpdate(publicops.Ref{ID: id}, publicops.IssuePatch{Assignee: publicops.Field[string]{Set: true, Value: ""}}),
	}})
	version = batchApplyRowVersion(t, ctx, f, id)
	req.ExpectedVersion = version - 1
	if _, err := fixture.Applier.ApplyReadyUpdate(ctx, req); !errors.Is(err, publicops.ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	assertAtomicApplyUnchanged(t, ctx, f, id, version, metadata)
	req.ExpectedVersion = version
	if _, err := fixture.Applier.ApplyReadyUpdate(ctx, req); err != nil {
		t.Fatal(err)
	}
	if batchApplyColumn(t, ctx, f, "title", id) != "updated" || batchApplyColumn(t, ctx, f, "assignee", id) != "" || batchApplyColumn(t, ctx, f, "status", id) != "open" {
		t.Fatal("ready update failed or implicitly claimed/closed the row")
	}
	if value, _ := batchApplyMetadataKey(t, ctx, f, id, "receipt"); string(value) != `"ready"` {
		t.Fatalf("metadata did not land with update: %s", value)
	}
	if n := batchApplyCount(t, ctx, f, "SELECT COUNT(*) FROM leases WHERE issue_id = ?", []any{id}); n != 0 {
		t.Fatalf("ready update created %d leases", n)
	}
}

func assertAtomicApplyUnchanged(t *testing.T, ctx context.Context, f BatchApplyFixture, id string, version int64, metadata string) {
	t.Helper()
	if batchApplyRowVersion(t, ctx, f, id) != version || batchApplyColumn(t, ctx, f, "metadata", id) != metadata || batchApplyColumn(t, ctx, f, "status", id) != "open" || batchApplyColumn(t, ctx, f, "title", id) != id {
		t.Fatal("refusal changed version, metadata, status or title")
	}
}
