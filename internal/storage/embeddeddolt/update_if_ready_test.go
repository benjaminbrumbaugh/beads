//go:build cgo

package embeddeddolt_test

import (
	"errors"
	"testing"

	"github.com/steveyegge/beads/internal/storage"
	"github.com/steveyegge/beads/internal/types"
)

func TestUpdateIssueCheckedRequireReadyAndVersion(t *testing.T) {
	te := newTestEnv(t, "readycas")
	ctx := t.Context()
	issue := &types.Issue{
		ID:        "readycas-1",
		Title:     "route candidate",
		Status:    types.StatusOpen,
		Priority:  2,
		IssueType: types.TypeTask,
	}
	if err := te.store.CreateIssue(ctx, issue, "tester"); err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	before, err := te.store.GetIssue(ctx, issue.ID)
	if err != nil {
		t.Fatalf("GetIssue before guarded update: %v", err)
	}

	if err := te.store.UpdateIssueChecked(ctx, issue.ID, map[string]interface{}{"priority": 1}, "tester", storage.UpdateIssueOptions{
		ExpectedVersion: &before.RowVersion,
		RequireReady:    true,
	}); err != nil {
		t.Fatalf("ready guarded update: %v", err)
	}

	readyAfter, err := te.store.GetIssue(ctx, issue.ID)
	if err != nil {
		t.Fatalf("GetIssue after ready guarded update: %v", err)
	}
	if readyAfter.Priority != 1 {
		t.Fatalf("priority after guarded update = %d, want 1", readyAfter.Priority)
	}

	if err := te.store.UpdateIssue(ctx, issue.ID, map[string]interface{}{"assignee": "other"}, "racer"); err != nil {
		t.Fatalf("assign candidate: %v", err)
	}
	assigned, err := te.store.GetIssue(ctx, issue.ID)
	if err != nil {
		t.Fatalf("GetIssue after assignment: %v", err)
	}
	if err := te.store.UpdateIssueChecked(ctx, issue.ID, map[string]interface{}{"priority": 0}, "tester", storage.UpdateIssueOptions{
		ExpectedVersion: &assigned.RowVersion,
		RequireReady:    true,
	}); !errors.Is(err, storage.ErrNotReady) {
		t.Fatalf("assigned guarded update error = %v, want ErrNotReady", err)
	}

	final, err := te.store.GetIssue(ctx, issue.ID)
	if err != nil {
		t.Fatalf("GetIssue after refused update: %v", err)
	}
	if final.Priority != 1 {
		t.Fatalf("refused guarded update changed priority = %d, want 1", final.Priority)
	}
}
