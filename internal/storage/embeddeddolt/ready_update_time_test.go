//go:build cgo

package embeddeddolt_test

import (
	"github.com/steveyegge/beads/internal/types"
	"testing"
	"time"
)

// Diagnostic for the fixture, not a driver repair: the pinned driver encodes
// supplied wall-clock timestamps without retaining their location. Ready-update
// compares the actually persisted instant, as the native consumer does.
func TestReadyUpdateTimeFixtureDiagnostic(t *testing.T) {
	te := newTestEnv(t, "ru")
	ctx := t.Context()
	local := time.Now().Add(time.Hour).Truncate(time.Second)
	utc := local.UTC()
	for _, tc := range []struct {
		name string
		date time.Time
	}{{"local", local}, {"utc", utc}} {
		id := "ru-" + tc.name
		if err := te.store.CreateIssue(ctx, &types.Issue{ID: id, Title: id, Status: types.StatusOpen, IssueType: types.TypeTask, Priority: 2, DeferUntil: &tc.date}, "tester"); err != nil {
			t.Fatal(err)
		}
		got, err := te.store.GetIssue(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		t.Logf("fixture=%s supplied=%s supplied_UTC=%s hydrated=%s operation_clock=%s hydrated_future=%v", tc.name, tc.date.Format(time.RFC3339), tc.date.UTC().Format(time.RFC3339), got.DeferUntil.Format(time.RFC3339), now.Format(time.RFC3339), got.DeferUntil.After(now))
		if tc.name == "utc" && (!got.DeferUntil.Equal(utc) || !got.DeferUntil.After(now)) {
			t.Fatalf("UTC fixture did not persist its future instant: %v/%v", got.DeferUntil, utc)
		}
	}
}
