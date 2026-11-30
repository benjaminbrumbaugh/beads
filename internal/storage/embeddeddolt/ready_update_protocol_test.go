//go:build cgo

package embeddeddolt_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/steveyegge/beads/internal/types"
	"github.com/steveyegge/beads/issueops"
)

// Reflect only at the new public boundary so this unchanged test compiles on
// the predecessor and reports a causal missing-capability RED, not a typo.
func invokeReadyUpdate(t *testing.T, ctx context.Context, role issueops.BatchApplier, id string, version int64, patch issueops.IssuePatch) (issueops.ApplyBatchResult, error) {
	t.Helper()
	method := reflect.ValueOf(role).MethodByName("ApplyReadyUpdate")
	if !method.IsValid() {
		t.Fatal("actual BatchApplier lacks ready-update")
	}
	req := reflect.New(method.Type().In(1)).Elem()
	for key, value := range map[string]any{"Actor": "tester", "IssueID": id, "ExpectedVersion": version, "Patch": patch, "ExcludeTypes": []string{"session"}, "ExcludeLabels": []string{"infra"}} {
		req.FieldByName(key).Set(reflect.ValueOf(value))
	}
	out := method.Call([]reflect.Value{reflect.ValueOf(ctx), req})
	var err error
	if !out[1].IsNil() {
		err = out[1].Interface().(error)
	}
	return out[0].Interface().(issueops.ApplyBatchResult), err
}

func TestReadyUpdateAtomicProtocol(t *testing.T) {
	past, future := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
	for _, name := range []string{"closed", "in_progress", "open", "past_open", "future_open", "deferred_past", "deferred_indefinite", "assigned", "excluded_type", "excluded_label", "blocked", "stale", "missing", "invalid_metadata", "normalized_blocked", "normalized_pinned"} {
		t.Run(name, func(t *testing.T) {
			te := newTestEnv(t, "ru")
			ctx := t.Context()
			issue := &types.Issue{ID: "ru-target", Title: "before", Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}
			switch name {
			case "closed":
				issue.Status = types.StatusClosed
				issue.ClosedAt = &past
			case "in_progress":
				issue.Status = types.StatusInProgress
			case "past_open":
				issue.DeferUntil = &past
			case "future_open":
				issue.DeferUntil = &future
			case "deferred_past":
				issue.Status = types.StatusDeferred
				issue.DeferUntil = &past
			case "deferred_indefinite":
				issue.Status = types.StatusDeferred
			case "assigned":
				issue.Assignee = "someone"
			case "excluded_type":
				issue.IssueType = types.IssueType("session")
			case "excluded_label":
				issue.Labels = []string{"infra"}
			case "normalized_blocked":
				issue.Status = types.StatusBlocked
			case "normalized_pinned":
				issue.Status = types.StatusPinned
			}
			if name == "excluded_type" {
				if err := te.store.SetConfig(ctx, "types.custom", "session"); err != nil {
					t.Fatal(err)
				}
			}
			if err := te.store.CreateIssue(ctx, issue, "tester"); err != nil {
				t.Fatal(err)
			}
			if name == "excluded_label" {
				if err := te.store.AddLabel(ctx, issue.ID, "infra", "tester"); err != nil {
					t.Fatal(err)
				}
			}
			if name == "blocked" {
				if err := te.store.CreateIssue(ctx, &types.Issue{ID: "ru-blocker", Title: "blocker", Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2}, "tester"); err != nil {
					t.Fatal(err)
				}
				if err := te.store.AddDependency(ctx, &types.Dependency{IssueID: issue.ID, DependsOnID: "ru-blocker", Type: types.DepBlocks}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := te.store.GetIssue(ctx, issue.ID)
			if err != nil {
				t.Fatal(err)
			}
			role, err := te.store.BatchApplier()
			if err != nil {
				t.Fatal(err)
			}
			version, id := before.RowVersion, before.ID
			if name == "stale" {
				version--
			}
			if name == "missing" {
				id = "ru-missing"
			}
			title := "after"
			patch := issueops.IssuePatch{Title: issueops.Field[string]{Set: true, Value: title}, Metadata: issueops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}}
			if name == "invalid_metadata" {
				patch.Metadata.Set["receipt"] = json.RawMessage(`{`)
			}
			eventsBefore, e := te.store.GetEvents(ctx, before.ID, 0)
			if e != nil {
				t.Fatal(e)
			}
			result, err := invokeReadyUpdate(t, ctx, role, id, version, patch)
			after, e := te.store.GetIssue(ctx, before.ID)
			if e != nil {
				t.Fatal(e)
			}
			eventsAfter, e := te.store.GetEvents(ctx, before.ID, 0)
			if e != nil {
				t.Fatal(e)
			}
			success := name == "open" || name == "past_open" || name == "normalized_blocked" || name == "normalized_pinned"
			if !success {
				if err == nil || len(result.Items) != 0 || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(eventsBefore, eventsAfter) {
					t.Fatalf("refusal not atomic: result=%+v err=%v before=%+v after=%+v", result, err, before, after)
				}
				if name == "stale" && !errors.Is(err, issueops.ErrVersionMismatch) {
					t.Fatalf("stale identity: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var meta map[string]string
			if e := json.Unmarshal(after.Metadata, &meta); e != nil {
				t.Fatal(e)
			}
			if after.Title != "after" || meta["sibling"] != "keep" || meta["receipt"] != "done" || after.Assignee != "" || after.StartedAt != nil || after.LeaseExpiresAt != nil || after.HeartbeatAt != nil || after.LeaseGrantedNode != "" || after.Status != before.Status || len(result.Items) != 1 || !result.Items[0].Changed {
				t.Fatalf("wrong atomic update/no-claim: result=%+v after=%+v", result, after)
			}
		})
	}
}
