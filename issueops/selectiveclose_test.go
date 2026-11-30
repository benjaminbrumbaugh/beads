package issueops

import (
	"context"
	"errors"
	"testing"
)

type oldSelectiveBackend struct{ calls int }

func (o *oldSelectiveBackend) ApplyBatch(context.Context, ApplyBatchRequest) (ApplyBatchResult, error) {
	o.calls++
	panic("must not emulate selective close")
}

func TestSelectiveCloseMissingCapabilityNeverCallsOldBatch(t *testing.T) {
	backend := &oldSelectiveBackend{}
	result, err := ApplySelectiveClose(t.Context(), backend, SelectiveCloseRequest{Actor: "tester", IssueID: "sc-target", ExpectedVersion: 1})
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) || backend.calls != 0 || len(result.Items) != 0 {
		t.Fatalf("missing capability: result=%+v err=%v calls=%d", result, err, backend.calls)
	}
}
