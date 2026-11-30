//go:build cgo

package uow

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/steveyegge/beads/internal/hooks"
	"github.com/steveyegge/beads/internal/storage/embeddeddolt"
	"github.com/steveyegge/beads/internal/types"
	publicops "github.com/steveyegge/beads/issueops"
)

// This exercises the actual independent UOW executor, repositories, pinned
// connection transaction and notification decorator on an embedded engine.
// It is not evidence for the unavailable TCP SQL-server/HTTP transport.
func TestSelectiveCloseUOWEmbeddedProtocol(t *testing.T) {
	for _, tc := range []struct {
		name         string
		child, stale bool
		refusal      error
	}{
		{"open_child", true, false, nil}, {"live_blocker", false, false, publicops.ErrCloseBlocked},
		{"stale", true, true, publicops.ErrVersionMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			beadsDir := filepath.Join(t.TempDir(), ".beads")
			store, err := embeddeddolt.Open(ctx, beadsDir, "sc", "main")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err = store.SetConfig(ctx, "issue_prefix", "sc"); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"sc-target", "sc-other"} {
				if err = store.CreateIssue(ctx, &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			dep := &types.Dependency{IssueID: "sc-target", DependsOnID: "sc-other", Type: types.DepBlocks}
			if tc.child {
				dep = &types.Dependency{IssueID: "sc-other", DependsOnID: "sc-target", Type: types.DepParentChild}
			}
			if err = store.AddDependency(ctx, dep, "tester"); err != nil {
				t.Fatal(err)
			}
			before, err := store.GetIssue(ctx, "sc-target")
			if err != nil {
				t.Fatal(err)
			}
			db, cleanup, err := embeddeddolt.OpenSQL(ctx, filepath.Join(beadsDir, "embeddeddolt"), "sc", "main")
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			provider := &doltSQLProvider{db: db, defaultBranch: "main"}
			var eventsBefore int
			if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE issue_id = ?", before.ID).Scan(&eventsBefore); err != nil {
				t.Fatal(err)
			}
			runner := &selectiveCommittedRunner{t: t, read: func() types.Status {
				var status types.Status
				if e := db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", before.ID).Scan(&status); e != nil {
					t.Fatal(e)
				}
				return status
			}}
			wrapped := NewNotifyingProvider(provider, Sinks{Hook: runner})
			source, ok := wrapped.(BatchApplierSource)
			if !ok {
				t.Fatal("notifying provider dropped BatchApplier")
			}
			role, err := source.BatchApplier()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok = role.(publicops.SelectiveCloseApplier); !ok {
				t.Fatal("actual wrapped UOW lacks selective operation")
			}
			version := before.RowVersion
			if tc.stale {
				version--
			}
			result, err := publicops.ApplySelectiveClose(ctx, role, publicops.SelectiveCloseRequest{Actor: "tester", IssueID: before.ID, ExpectedVersion: version, Reason: "done", Metadata: publicops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}})
			var status, otherStatus, reason string
			var metadata []byte
			var afterVersion int64
			var eventsAfter int
			if e := db.QueryRowContext(ctx, "SELECT status,metadata,row_lock,close_reason FROM issues WHERE id = ?", before.ID).Scan(&status, &metadata, &afterVersion, &reason); e != nil {
				t.Fatal(e)
			}
			if e := db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", "sc-other").Scan(&otherStatus); e != nil {
				t.Fatal(e)
			}
			if e := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE issue_id = ?", before.ID).Scan(&eventsAfter); e != nil {
				t.Fatal(e)
			}
			if otherStatus != "open" {
				t.Fatalf("related row changed: %s", otherStatus)
			}
			if tc.refusal != nil {
				if !errors.Is(err, tc.refusal) || len(result.Items) != 0 || status != string(before.Status) || string(metadata) != string(before.Metadata) || afterVersion != before.RowVersion || eventsAfter != eventsBefore || len(runner.events) != 0 {
					t.Fatalf("refusal partially mutated: err=%v status=%s metadata=%s version=%d events=%d/%d hooks=%v", err, status, metadata, afterVersion, eventsBefore, eventsAfter, runner.events)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var meta map[string]string
			if e := json.Unmarshal(metadata, &meta); e != nil {
				t.Fatal(e)
			}
			if status != "closed" || reason != "done" || meta["sibling"] != "keep" || meta["receipt"] != "done" || eventsAfter-eventsBefore != 2 || !reflect.DeepEqual(runner.events, []string{hooks.EventUpdate, hooks.EventClose}) || len(result.Items) != 2 {
				t.Fatalf("wrong result=%+v status=%s reason=%s metadata=%s events=%d hooks=%v", result, status, reason, metadata, eventsAfter-eventsBefore, runner.events)
			}
		})
	}
}

type selectiveCommittedRunner struct {
	t      *testing.T
	read   func() types.Status
	events []string
}

func (r *selectiveCommittedRunner) Run(event string, issue *types.Issue) {
	r.t.Helper()
	if r.read() != types.StatusClosed {
		r.t.Fatal("hook fired before commit")
	}
	if issue == nil || issue.ID != "sc-target" {
		r.t.Fatalf("wrong hook issue %+v", issue)
	}
	r.events = append(r.events, event)
}
