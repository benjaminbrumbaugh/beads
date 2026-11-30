package telemetry

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/steveyegge/beads/issueops"
)

type selectiveTelemetryBackend struct {
	issueops.BatchApplier
	calls   int
	request issueops.SelectiveCloseRequest
	err     error
}

func (b *selectiveTelemetryBackend) ApplySelectiveClose(_ context.Context, r issueops.SelectiveCloseRequest) (issueops.ApplyBatchResult, error) {
	b.calls++
	b.request = r
	return issueops.ApplyBatchResult{}, b.err
}

type oldSelectiveTelemetryBackend struct{ calls int }

func (b *oldSelectiveTelemetryBackend) ApplyBatch(context.Context, issueops.ApplyBatchRequest) (issueops.ApplyBatchResult, error) {
	b.calls++
	panic("must not fall back")
}

func TestSelectiveCloseTelemetryForwardsOrRefusesBeforeMutation(t *testing.T) {
	t.Setenv("BD_OTEL_STDOUT", "true")
	base := WrapStorage(&fakeDoltStore{}).(*InstrumentedStorage)
	request := issueops.SelectiveCloseRequest{Actor: "tester", IssueID: "sc-target", ExpectedVersion: 8, Reason: "done"}
	sentinel := errors.New("commit refused")
	for _, err := range []error{nil, sentinel} {
		inner := &selectiveTelemetryBackend{err: err}
		role := base.WrapBatchApplier(inner)
		if _, ok := role.(issueops.SelectiveCloseApplier); !ok {
			t.Fatal("telemetry dropped optional operation")
		}
		_, got := issueops.ApplySelectiveClose(t.Context(), role, request)
		if !errors.Is(got, err) || inner.calls != 1 || !reflect.DeepEqual(inner.request, request) {
			t.Fatalf("err=%v calls=%d request=%+v", got, inner.calls, inner.request)
		}
	}
	old := &oldSelectiveTelemetryBackend{}
	_, err := issueops.ApplySelectiveClose(t.Context(), base.WrapBatchApplier(old), request)
	var unsupported *issueops.ErrUnsupported
	if !errors.As(err, &unsupported) || old.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, old.calls)
	}
}
