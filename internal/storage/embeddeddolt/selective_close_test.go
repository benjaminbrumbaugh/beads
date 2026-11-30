//go:build cgo

package embeddeddolt_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"errors"
	"github.com/steveyegge/beads/internal/storage/domain"
	domaindb "github.com/steveyegge/beads/internal/storage/domain/db"
	"github.com/steveyegge/beads/internal/storage/embeddeddolt"
	storageops "github.com/steveyegge/beads/internal/storage/issueops"
	"testing"

	"github.com/steveyegge/beads/internal/storage"
	"github.com/steveyegge/beads/internal/types"
	"github.com/steveyegge/beads/issueops"
)

// This is a real embedded-executor witness, not a substitute implementation.
// Force=false must preserve blockers, but cannot also admit open children.
func TestSelectiveCloseLegacyForceBoundary(t *testing.T) {
	for _, tc := range []struct {
		name         string
		child, force bool
		refusal      error
	}{
		{"children_default", true, false, storage.ErrCloseOpenChildren},
		{"children_force", true, true, nil},
		{"blocker_default", false, false, storage.ErrCloseBlocked},
		{"blocker_force", false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selectiveCloseLegacyWitness(t, tc.child, tc.force, tc.refusal)
		})
	}
}

func selectiveCloseLegacyWitness(t *testing.T, child, force bool, wantErr error) {
	t.Helper()
	te := newTestEnv(t, "sc")
	ctx := t.Context()
	for _, id := range []string{"sc-target", "sc-other"} {
		row := &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}
		if err := te.store.CreateIssue(ctx, row, "tester"); err != nil {
			t.Fatal(err)
		}
	}
	dep := &types.Dependency{IssueID: "sc-target", DependsOnID: "sc-other", Type: types.DepBlocks}
	if child {
		dep = &types.Dependency{IssueID: "sc-other", DependsOnID: "sc-target", Type: types.DepParentChild}
	}
	if err := te.store.AddDependency(ctx, dep, "tester"); err != nil {
		t.Fatal(err)
	}
	before, err := te.store.GetIssue(ctx, "sc-target")
	if err != nil {
		t.Fatal(err)
	}
	status := issueops.StatusOpen
	role, err := te.store.BatchApplier()
	if err != nil {
		t.Fatal(err)
	}
	result, err := role.ApplyBatch(ctx, issueops.ApplyBatchRequest{Actor: "tester", Items: []issueops.ApplyItem{
		{Kind: issueops.ItemUpdate, Update: &issueops.UpdateItem{Target: issueops.Ref{ID: before.ID}, ExpectedVersion: &before.RowVersion, ExpectedStatus: &status, Patch: issueops.IssuePatch{Metadata: issueops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}}}},
		{Kind: issueops.ItemClose, Close: &issueops.CloseItem{Target: issueops.Ref{ID: before.ID}, Reason: "done", Force: force}},
	}})
	after, readErr := te.store.GetIssue(ctx, "sc-target")
	if readErr != nil {
		t.Fatal(readErr)
	}
	other, readErr := te.store.GetIssue(ctx, "sc-other")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if other.Status != types.StatusOpen {
		t.Errorf("related issue changed: %s", other.Status)
	}
	if err != nil {
		if len(result.Items) != 0 {
			t.Errorf("refusal returned populated outcomes: %+v", result)
		}
		if after.Status != before.Status || string(after.Metadata) != string(before.Metadata) || after.RowVersion != before.RowVersion {
			t.Errorf("refusal partially mutated target: before=%+v after=%+v", before, after)
		}
	} else {
		if after.Status != types.StatusClosed || after.CloseReason != "done" {
			t.Errorf("close not persisted: %+v", after)
		}
		var meta map[string]string
		if e := json.Unmarshal(after.Metadata, &meta); e != nil {
			t.Fatal(e)
		}
		if meta["sibling"] != "keep" || meta["receipt"] != "done" {
			t.Errorf("metadata not merged: %s", after.Metadata)
		}
	}
	if wantErr == nil && err != nil {
		t.Fatalf("required close refused: %v", err)
	}
	if wantErr != nil && !errors.Is(err, wantErr) {
		t.Fatalf("error=%v want=%v", err, wantErr)
	}
}

func TestSelectiveCloseProtocol(t *testing.T) {
	for _, tc := range []struct {
		name         string
		child, stale bool
		refusal      error
	}{
		{"open_child", true, false, nil}, {"live_blocker", false, false, storage.ErrCloseBlocked},
		{"stale", true, true, storage.ErrVersionMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			te := newTestEnv(t, "sc")
			ctx := t.Context()
			for _, id := range []string{"sc-target", "sc-other"} {
				if err := te.store.CreateIssue(ctx, &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			dep := &types.Dependency{IssueID: "sc-target", DependsOnID: "sc-other", Type: types.DepBlocks}
			if tc.child {
				dep = &types.Dependency{IssueID: "sc-other", DependsOnID: "sc-target", Type: types.DepParentChild}
			}
			if err := te.store.AddDependency(ctx, dep, "tester"); err != nil {
				t.Fatal(err)
			}
			before, err := te.store.GetIssue(ctx, "sc-target")
			if err != nil {
				t.Fatal(err)
			}
			role, err := te.store.BatchApplier()
			if err != nil {
				t.Fatal(err)
			}
			version := before.RowVersion
			if tc.stale {
				version--
			}
			result, err := invokeSelectiveClose(t, ctx, role, before.ID, version)
			after, e := te.store.GetIssue(ctx, before.ID)
			if e != nil {
				t.Fatal(e)
			}
			other, e := te.store.GetIssue(ctx, "sc-other")
			if e != nil {
				t.Fatal(e)
			}
			if other.Status != types.StatusOpen {
				t.Fatalf("related row changed: %+v", other)
			}
			if tc.refusal != nil {
				if !errors.Is(err, tc.refusal) {
					t.Fatalf("err=%v want=%v", err, tc.refusal)
				}
				if len(result.Items) != 0 || after.Status != before.Status || string(after.Metadata) != string(before.Metadata) || after.RowVersion != before.RowVersion {
					t.Fatalf("partial mutation: before=%+v after=%+v result=%+v", before, after, result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var metadata map[string]string
			if e := json.Unmarshal(after.Metadata, &metadata); e != nil {
				t.Fatal(e)
			}
			if after.Status != types.StatusClosed || after.CloseReason != "done" || metadata["sibling"] != "keep" || metadata["receipt"] != "done" || len(result.Items) != 2 {
				t.Fatalf("wrong selective close: %+v metadata=%s result=%+v", after, after.Metadata, result)
			}
		})
	}
}

// Reflection keeps the pre-implementation RED behavioral: a missing optional
// method on the actual supplied role, not an undefined Go identifier.
func invokeSelectiveClose(t *testing.T, ctx context.Context, role issueops.BatchApplier, id string, version int64) (issueops.ApplyBatchResult, error) {
	t.Helper()
	method := reflect.ValueOf(role).MethodByName("ApplySelectiveClose")
	if !method.IsValid() {
		t.Fatal("actual BatchApplier does not acknowledge ApplySelectiveClose")
	}
	request := reflect.New(method.Type().In(1)).Elem()
	for name, value := range map[string]any{"Actor": "tester", "IssueID": id, "ExpectedVersion": version, "Reason": "done", "Metadata": issueops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}} {
		request.FieldByName(name).Set(reflect.ValueOf(value))
	}
	values := method.Call([]reflect.Value{reflect.ValueOf(ctx), request})
	result := values[0].Interface().(issueops.ApplyBatchResult)
	if values[1].IsNil() {
		return result, nil
	}
	return result, values[1].Interface().(error)
}

// Two independent connections in ONE owned OpenSQL native pool bind snapshots
// before either write. This does not prove independent engine/server parity. Causal channel
// barriers hold both writes uncommitted, then commit the close before the edge.
// This is a negative serialization witness, not a row-version read/write race.
func TestSelectiveCloseConcurrentBlockerInsert(t *testing.T) {
	selectiveCloseRace(t, types.DepBlocks, "insert")
}

func TestSelectiveCloseConcurrentBlockerWriters(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		depType      types.DependencyType
	}{
		{"conditional_blocks", "insert", types.DepConditionalBlocks},
		{"domain_blocker_insert", "domain_insert", types.DepBlocks},
		{"waits_for", "insert", types.DepWaitsFor},
		{"blocker_reopen", "reopen", types.DepBlocks},
		{"waiter_child_insert", "child_insert", types.DepWaitsFor},
		{"waiter_child_reopen", "child_reopen", types.DepWaitsFor},
		{"waiter_closed_child_remove", "child_remove", types.DepWaitsFor},
	} {
		t.Run(tc.name, func(t *testing.T) { selectiveCloseRace(t, tc.depType, tc.action) })
	}
}

func selectiveCloseRace(t *testing.T, depType types.DependencyType, action string) {
	t.Helper()
	te := newTestEnv(t, "sc")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, id := range []string{"sc-target", "sc-other"} {
		if err := te.store.CreateIssue(ctx, &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2}, "tester"); err != nil {
			t.Fatal(err)
		}
	}
	if action != "insert" && action != "domain_insert" {
		if action == "reopen" {
			if _, err := te.store.CloseIssueChecked(ctx, "sc-other", "tester", storage.CloseIssueOptions{Force: true}); err != nil {
				t.Fatal(err)
			}
		} else {
			for _, id := range []string{"sc-child", "sc-closed"} {
				if err := te.store.CreateIssue(ctx, &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			if action == "child_reopen" || action == "child_remove" {
				if _, err := te.store.CloseIssueChecked(ctx, "sc-closed", "tester", storage.CloseIssueOptions{Force: true}); err != nil {
					t.Fatal(err)
				}
				if err := te.store.AddDependency(ctx, &types.Dependency{IssueID: "sc-closed", DependsOnID: "sc-other", Type: types.DepParentChild}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			if action == "child_remove" {
				if err := te.store.AddDependency(ctx, &types.Dependency{IssueID: "sc-child", DependsOnID: "sc-other", Type: types.DepParentChild}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
		}
		metadata := "{}"
		if action == "child_remove" {
			metadata = `{"gate":"any-children"}`
		}
		if err := te.store.AddDependency(ctx, &types.Dependency{IssueID: "sc-target", DependsOnID: "sc-other", Type: depType, Metadata: metadata}, "tester"); err != nil {
			t.Fatal(err)
		}
	}
	before, err := te.store.GetIssue(ctx, "sc-target")
	if err != nil {
		t.Fatal(err)
	}
	dbClose, cleanupClose, err := embeddeddolt.OpenSQL(ctx, te.dataDir, te.database, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupClose()
	dbEdge := dbClose // A second engine open is forbidden by driver ownership; use its existing two-connection pool.
	txClose, err := dbClose.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer txClose.Rollback()
	txEdge, err := dbEdge.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer txEdge.Rollback()
	var status string
	if err = txClose.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", before.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if err = txEdge.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", before.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	plan, err := storage.PlanSelectiveClose(issueops.SelectiveCloseRequest{Actor: "tester", IssueID: before.ID, ExpectedVersion: before.RowVersion, Reason: "done", Metadata: issueops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}})
	if err != nil {
		t.Fatal(err)
	}
	closeWritten, edgeWritten := make(chan error, 1), make(chan error, 1)
	closeCommit, edgeCommit := make(chan error, 1), make(chan error, 1)
	releaseClose, releaseEdge := make(chan struct{}, 1), make(chan struct{}, 1)
	defer close(releaseClose)
	defer close(releaseEdge)
	go func() {
		_, _, e := storageops.ApplyBatchInTx(ctx, txClose, plan)
		closeWritten <- e
		if e != nil {
			closeCommit <- e
			return
		}
		<-releaseClose
		closeCommit <- txClose.Commit()
	}()
	if err = <-closeWritten; err != nil {
		t.Fatal(err)
	}
	go func() {
		var e error
		switch action {
		case "domain_insert":
			e = domaindb.NewDependencySQLRepository(txEdge).Insert(ctx, &types.Dependency{IssueID: before.ID, DependsOnID: "sc-other", Type: depType}, "tester", domain.DepInsertOpts{})
		case "reopen":
			_, e = storageops.ReopenIssueInTx(ctx, txEdge, "sc-other", "again", "tester")
		case "child_reopen":
			_, e = storageops.ReopenIssueInTx(ctx, txEdge, "sc-closed", "again", "tester")
		case "child_remove":
			_, e = storageops.RemoveDependencyInTx(ctx, txEdge, "sc-closed", "sc-other", "tester", false)
		case "child_insert":
			_, e = storageops.AddDependencyInTx(ctx, txEdge, &types.Dependency{IssueID: "sc-child", DependsOnID: "sc-other", Type: types.DepParentChild}, "tester", storageops.AddDependencyOpts{})
		default:
			_, e = storageops.AddDependencyInTx(ctx, txEdge, &types.Dependency{IssueID: before.ID, DependsOnID: "sc-other", Type: depType, Metadata: `{"also_blocks":true}`}, "tester", storageops.AddDependencyOpts{})
		}
		edgeWritten <- e
		if e != nil {
			edgeCommit <- e
			return
		}
		<-releaseEdge
		edgeCommit <- txEdge.Commit()
	}()
	if err = <-edgeWritten; err != nil {
		t.Fatal(err)
	}
	closeCells, edgeCells := selectiveCoordinationCells(t, ctx, txClose), selectiveCoordinationCells(t, ctx, txEdge)
	shared := 0
	for key, closeValue := range closeCells {
		if edgeValue, ok := edgeCells[key]; ok && closeValue != edgeValue {
			shared++
		}
	}
	if shared < 2 {
		t.Fatalf("writers lack matching distinct-value coordination cells: close=%v writer=%v", closeCells, edgeCells)
	}
	t.Logf("matching coordination cells with distinct values: %d", shared)
	releaseClose <- struct{}{}
	closeErr := <-closeCommit
	releaseEdge <- struct{}{}
	edgeErr := <-edgeCommit
	t.Logf("causally ordered native-pool connection commits: close=%v blocker=%v", closeErr, edgeErr)
	if closeErr == nil && edgeErr == nil {
		t.Fatal("write skew: selective close and unseen live blocker both committed")
	}
	if closeErr == nil {
		var status string
		var metadata []byte
		if err := dbClose.QueryRowContext(ctx, "SELECT status,metadata FROM issues WHERE id = ?", before.ID).Scan(&status, &metadata); err != nil {
			t.Fatal(err)
		}
		var meta map[string]string
		if err := json.Unmarshal(metadata, &meta); err != nil {
			t.Fatal(err)
		}
		if status != "closed" || meta["receipt"] != "done" {
			t.Fatalf("winner state lost: status=%s metadata=%s", status, metadata)
		}
	}
	for _, err := range []error{closeErr, edgeErr} {
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "conflict") && !strings.Contains(strings.ToLower(err.Error()), "retry") && !strings.Contains(strings.ToLower(err.Error()), "deadlock") {
			t.Fatalf("unexpected non-serialization failure: %v", err)
		}
	}
}

func selectiveCoordinationCells(t *testing.T, ctx context.Context, tx *sql.Tx) map[string]string {
	t.Helper()
	rows, err := tx.QueryContext(ctx, "SELECT `key`,value FROM local_metadata WHERE `key` LIKE 'dependency-coordination/%'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		result[key] = value
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}
