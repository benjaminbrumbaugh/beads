//go:build cgo

package uow

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/steveyegge/beads/internal/storage/embeddeddolt"
	storageops "github.com/steveyegge/beads/internal/storage/issueops"
	"github.com/steveyegge/beads/internal/types"
	publicops "github.com/steveyegge/beads/issueops"
)

func TestReadyUpdateUOWMissingDomainBeforeData(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		uw := &oldSelectiveUOW{}
		var provider UnitOfWorkProvider = providerFunc(func(context.Context) (UnitOfWork, error) { return uw, nil })
		if wrapped {
			provider = NewNotifyingProvider(provider, Sinks{})
		}
		role, err := NewBatchApplier(provider)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := role.(publicops.ReadyUpdateApplier); !ok {
			t.Fatal("UOW lacks acknowledged ready-update")
		}
		_, err = publicops.ApplyReadyUpdate(t.Context(), role, publicops.ReadyUpdateRequest{Actor: "tester", IssueID: "ru-target", ExpectedVersion: 1})
		var unsupported *publicops.ErrUnsupported
		if !errors.As(err, &unsupported) || uw.commits != 0 {
			t.Fatalf("missing domain support: err=%v commits=%d", err, uw.commits)
		}
	}
}

func TestReadyUpdateUOWEmbeddedProtocol(t *testing.T) {
	for _, name := range []string{"ready", "blocked", "stale"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			dir := filepath.Join(t.TempDir(), ".beads")
			store, err := embeddeddolt.Open(ctx, dir, "ru", "main")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err = store.SetConfig(ctx, "issue_prefix", "ru"); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"ru-target", "ru-blocker"} {
				if err = store.CreateIssue(ctx, &types.Issue{ID: id, Title: "before", Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			if name == "blocked" {
				if err = store.AddDependency(ctx, &types.Dependency{IssueID: "ru-target", DependsOnID: "ru-blocker", Type: types.DepBlocks}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := store.GetIssue(ctx, "ru-target")
			if err != nil {
				t.Fatal(err)
			}
			db, cleanup, err := embeddeddolt.OpenSQL(ctx, filepath.Join(dir, "embeddeddolt"), "ru", "main")
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			var eventsBefore int
			if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE issue_id = ?", before.ID).Scan(&eventsBefore); err != nil {
				t.Fatal(err)
			}
			runner := &readyCommittedRunner{t: t, read: func() string {
				var title string
				if e := db.QueryRowContext(ctx, "SELECT title FROM issues WHERE id = ?", before.ID).Scan(&title); e != nil {
					t.Fatal(e)
				}
				return title
			}}
			provider := NewNotifyingProvider(&doltSQLProvider{db: db, defaultBranch: "main"}, Sinks{Hook: runner})
			role, err := NewBatchApplier(provider)
			if err != nil {
				t.Fatal(err)
			}
			version := before.RowVersion
			if name == "stale" {
				version--
			}
			result, err := publicops.ApplyReadyUpdate(ctx, role, publicops.ReadyUpdateRequest{Actor: "tester", IssueID: before.ID, ExpectedVersion: version, Patch: publicops.IssuePatch{Title: publicops.Field[string]{Set: true, Value: "after"}, Metadata: publicops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}}})
			after, e := storageops.GetIssueInTx(ctx, db, before.ID)
			if e != nil {
				t.Fatal(e)
			}
			var eventsAfter int
			if e = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE issue_id = ?", before.ID).Scan(&eventsAfter); e != nil {
				t.Fatal(e)
			}
			if name != "ready" {
				want := publicops.ErrNotReady
				if name == "stale" {
					want = publicops.ErrVersionMismatch
				}
				if !errors.Is(err, want) || len(result.Items) != 0 || !reflect.DeepEqual(before, after) || eventsBefore != eventsAfter || runner.calls != 0 {
					t.Fatalf("non-atomic refusal: err=%v before=%+v after=%+v events=%d/%d hooks=%d", err, before, after, eventsBefore, eventsAfter, runner.calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var meta map[string]string
			if e = json.Unmarshal(after.Metadata, &meta); e != nil {
				t.Fatal(e)
			}
			if after.Title != "after" || meta["sibling"] != "keep" || meta["receipt"] != "done" || after.Assignee != "" || after.Status != types.StatusOpen || after.StartedAt != nil || len(result.Items) != 1 || runner.calls != 1 || eventsAfter-eventsBefore != 1 {
				t.Fatalf("wrong update: after=%+v result=%+v hooks=%d events=%d", after, result, runner.calls, eventsAfter-eventsBefore)
			}
		})
	}
}

type readyCommittedRunner struct {
	t     *testing.T
	read  func() string
	calls int
}

func (r *readyCommittedRunner) Run(event string, issue *types.Issue) {
	r.t.Helper()
	if event != "update" || issue == nil || issue.ID != "ru-target" || r.read() != "after" {
		r.t.Fatalf("incorrect/precommit notification: event=%s issue=%+v", event, issue)
	}
	r.calls++
}
