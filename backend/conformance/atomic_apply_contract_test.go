//go:build cgo

package conformance_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/steveyegge/beads/backend/conformance"
	"github.com/steveyegge/beads/internal/storage/embeddeddolt"
	"github.com/steveyegge/beads/issueops"
)

// Exercise the bundle's actual dispatch with a real embedded adapter; an AST
// call alone is not proof that a contract ran. No server or TestMain is needed.
func TestAtomicRoleContracts(t *testing.T) {
	if os.Getenv("BEADS_TEST_EMBEDDED_DOLT") != "1" {
		t.Skip("set BEADS_TEST_EMBEDDED_DOLT=1 to run embedded dolt tests")
	}
	factory := func(t *testing.T) conformance.BatchApplyFixture {
		ctx := t.Context()
		beadsDir := filepath.Join(t.TempDir(), ".beads")
		store, err := embeddeddolt.Open(ctx, beadsDir, "atomic", "main")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := store.SetConfig(ctx, "issue_prefix", "atomic"); err != nil {
			t.Fatal(err)
		}
		role, err := store.BatchApplier()
		if err != nil {
			t.Fatal(err)
		}
		return conformance.BatchApplyFixture{IssuePrefix: "atomic", BatchApplier: role, CreateIssue: store.CreateIssue,
			QueryScalar: func(ctx context.Context, query string, args []any, dest ...any) error {
				db, cleanup, err := embeddeddolt.OpenSQL(ctx, filepath.Join(beadsDir, "embeddeddolt"), "atomic", "main")
				if err != nil {
					return err
				}
				defer cleanup()
				return db.QueryRowContext(ctx, query, args...).Scan(dest...)
			}}
	}
	conformance.RunRoleContracts(t, t.Context(), conformance.RoleContractBundle{
		SelectiveClose: func(t *testing.T) *conformance.SelectiveCloseFixture {
			f := factory(t)
			return &conformance.SelectiveCloseFixture{BatchApplyFixture: f, Applier: f.BatchApplier.(issueops.SelectiveCloseApplier)}
		},
		ReadyUpdate: func(t *testing.T) *conformance.ReadyUpdateFixture {
			f := factory(t)
			return &conformance.ReadyUpdateFixture{BatchApplyFixture: f, Applier: f.BatchApplier.(issueops.ReadyUpdateApplier)}
		},
	})
}
