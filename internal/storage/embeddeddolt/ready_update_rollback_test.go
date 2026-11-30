//go:build cgo

package embeddeddolt_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/steveyegge/beads/internal/storage"
	"github.com/steveyegge/beads/internal/storage/domain"
	domaindb "github.com/steveyegge/beads/internal/storage/domain/db"
	"github.com/steveyegge/beads/internal/storage/embeddeddolt"
	storageops "github.com/steveyegge/beads/internal/storage/issueops"
	"github.com/steveyegge/beads/internal/types"
	"github.com/steveyegge/beads/issueops"
)

// Independent native-pool transactions, not a second embedded runtime/server.
// Both snapshots precede admission; the competing writer changes eligibility
// without needing to change the issue RowVersion.
func TestReadyUpdateConcurrentWriterWinsRollback(t *testing.T) {
	for _, action := range []string{"blocking_edge", "label_add", "domain_label_add"} {
		t.Run(action, func(t *testing.T) {
			te := newTestEnv(t, "ru")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			for _, id := range []string{"ru-target", "ru-blocker"} {
				if err := te.store.CreateIssue(ctx, &types.Issue{ID: id, Title: "before", Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, Metadata: json.RawMessage(`{"sibling":"keep"}`)}, "tester"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := te.store.GetIssue(ctx, "ru-target")
			if err != nil {
				t.Fatal(err)
			}
			db, cleanup, err := embeddeddolt.OpenSQL(ctx, te.dataDir, te.database, "main")
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			// Compare durable bytes with durable bytes, retaining a nonempty
			// sibling and forbidding any leaked receipt on the losing update.
			var metadataBefore []byte
			if err = db.QueryRowContext(ctx, "SELECT metadata FROM issues WHERE id = ?", before.ID).Scan(&metadataBefore); err != nil {
				t.Fatal(err)
			}
			var baseline, projected map[string]string
			if err = json.Unmarshal(metadataBefore, &baseline); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(before.Metadata, &projected); err != nil {
				t.Fatal(err)
			}
			if baseline["sibling"] != "keep" || projected["sibling"] != "keep" {
				t.Fatalf("bad baseline raw=%s hydrated=%s", metadataBefore, before.Metadata)
			}
			t.Logf("pre-operation raw metadata=%s hydrated=%s", metadataBefore, before.Metadata)
			admission, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer admission.Rollback()
			writer, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback()
			for _, tx := range []storageops.DBTX{admission, writer} {
				var status string
				if err = tx.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", before.ID).Scan(&status); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := storage.PlanReadyUpdate(issueops.ReadyUpdateRequest{Actor: "tester", IssueID: before.ID, ExpectedVersion: before.RowVersion, ExcludeLabels: []string{"infra"}, Patch: issueops.IssuePatch{Title: issueops.Field[string]{Set: true, Value: "after"}, Metadata: issueops.MetadataPatch{Set: map[string]json.RawMessage{"receipt": json.RawMessage(`"done"`)}}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = storageops.ApplyBatchInTx(ctx, admission, plan); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "blocking_edge":
				_, err = storageops.AddDependencyInTx(ctx, writer, &types.Dependency{IssueID: before.ID, DependsOnID: "ru-blocker", Type: types.DepBlocks}, "tester", storageops.AddDependencyOpts{})
			case "label_add":
				err = storageops.AddLabelInTx(ctx, writer, "labels", "events", before.ID, "infra", "tester")
			case "domain_label_add":
				err = domaindb.NewLabelSQLRepository(writer).Insert(ctx, before.ID, "infra", "tester", domain.LabelOpts{})
			}
			if err != nil {
				t.Fatal(err)
			}
			// The label/edge writer still sees the original lifecycle version.
			var writerVersion int64
			if err = writer.QueryRowContext(ctx, "SELECT row_lock FROM issues WHERE id = ?", before.ID).Scan(&writerVersion); err != nil {
				t.Fatal(err)
			}
			if writerVersion != before.RowVersion {
				t.Fatalf("fixture unexpectedly changes lifecycle revision: %d/%d", writerVersion, before.RowVersion)
			}
			writerErr := writer.Commit()
			admittedErr := admission.Commit()
			t.Logf("ordered native-pool commits: ready=%v writer=%v", admittedErr, writerErr)
			if admittedErr == nil && writerErr == nil {
				t.Fatal("write skew: ready-update and unseen disqualifying writer both committed")
			}
			for _, e := range []error{admittedErr, writerErr} {
				if e != nil && !strings.Contains(strings.ToLower(e.Error()), "conflict") && !strings.Contains(strings.ToLower(e.Error()), "retry") && !strings.Contains(strings.ToLower(e.Error()), "deadlock") {
					t.Fatalf("not a serialization refusal: %v", e)
				}
			}
			var title, assignee, status string
			var metadata []byte
			var persistedVersion int64
			if err = db.QueryRowContext(ctx, "SELECT title,COALESCE(assignee,''),status,metadata,row_lock FROM issues WHERE id = ?", before.ID).Scan(&title, &assignee, &status, &metadata, &persistedVersion); err != nil {
				t.Fatal(err)
			}
			if admittedErr == nil {
				var meta map[string]string
				if err = json.Unmarshal(metadata, &meta); err != nil {
					t.Fatal(err)
				}
				if title != "after" || meta["receipt"] != "done" {
					t.Fatalf("winner lost atomic fields/metadata: %s %s", title, metadata)
				}
			} else {
				var meta map[string]string
				if err = json.Unmarshal(metadata, &meta); err != nil {
					t.Fatal(err)
				}
				if title != "before" || string(metadata) != string(metadataBefore) || meta["sibling"] != "keep" || meta["receipt"] != "" || persistedVersion != before.RowVersion {
					t.Fatalf("losing update leaked fields/metadata/version: title=%s metadata=%s baseline=%s version=%d/%d", title, metadata, metadataBefore, persistedVersion, before.RowVersion)
				}
			}
			if assignee != "" || status != "open" {
				t.Fatalf("implicit claim: status=%s assignee=%s", status, assignee)
			}
		})
	}
}
