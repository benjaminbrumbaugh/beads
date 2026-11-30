package issueops

import (
	"context"
	"errors"
	"testing"
)

type oldReadyBackend struct{ calls int }

func (o *oldReadyBackend) ApplyBatch(context.Context, ApplyBatchRequest) (ApplyBatchResult, error) {
	o.calls++
	panic("must not emulate ready close")
}

func TestReadyUpdateMissingCapabilityNeverCallsOldBatch(t *testing.T) {
	backend := &oldReadyBackend{}
	result, err := ApplyReadyUpdate(t.Context(), backend, ReadyUpdateRequest{Actor: "tester", IssueID: "ru-target", ExpectedVersion: 1})
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) || backend.calls != 0 || len(result.Items) != 0 {
		t.Fatalf("missing capability: result=%+v err=%v calls=%d", result, err, backend.calls)
	}
}
