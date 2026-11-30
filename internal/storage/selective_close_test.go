package storage

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/steveyegge/beads/issueops"
)

type selectiveHookBackend struct {
	fakeBatchApplier
	request issueops.SelectiveCloseRequest
	calls   int
}

func (b *selectiveHookBackend) ApplySelectiveClose(_ context.Context, r issueops.SelectiveCloseRequest) (issueops.ApplyBatchResult, error) {
	b.request = r
	b.calls++
	return b.result, b.err
}

type oldSelectiveHookBackend struct{ calls int }

func (b *oldSelectiveHookBackend) ApplyBatch(context.Context, issueops.ApplyBatchRequest) (issueops.ApplyBatchResult, error) {
	b.calls++
	panic("old batch must not be called")
}

func TestSelectiveCloseHookWrapperForwardsAndCompletesOnce(t *testing.T) {
	request := issueops.SelectiveCloseRequest{Actor: "tester", IssueID: "sc-target", ExpectedVersion: 9, Reason: "done"}
	for _, refuse := range []bool{false, true} {
		hooks := &recordingBatchApplyHooks{}
		inner := &selectiveHookBackend{fakeBatchApplier: fakeBatchApplier{result: issueops.ApplyBatchResult{Items: []issueops.ItemResult{batchApplyItemResult(issueops.ItemUpdate, "sc-target", true), batchApplyItemResult(issueops.ItemClose, "sc-target", true)}}}}
		sentinel := errors.New("commit refused")
		if refuse {
			inner.err = sentinel
			inner.result = issueops.ApplyBatchResult{}
		}
		role := issueops.BatchApplier(&hookBatchApplier{inner: inner, hooks: hooks})
		if _, ok := role.(issueops.SelectiveCloseApplier); !ok {
			t.Fatal("wrapper dropped operation")
		}
		_, err := issueops.ApplySelectiveClose(t.Context(), role, request)
		if inner.calls != 1 || !reflect.DeepEqual(inner.request, request) {
			t.Fatalf("forwarding: %+v", inner)
		}
		if refuse {
			if !errors.Is(err, sentinel) || len(hooks.completions) != 0 {
				t.Fatalf("rollback hooks=%v err=%v", hooks.completions, err)
			}
		} else if err != nil || !reflect.DeepEqual(hooks.completions, []string{"update:sc-target", "close:sc-target"}) {
			t.Fatalf("hooks=%v err=%v", hooks.completions, err)
		}
	}
}

func TestSelectiveCloseHookWrapperMissingInnerRefusesBeforeMutation(t *testing.T) {
	inner := &oldSelectiveHookBackend{}
	hooks := &recordingBatchApplyHooks{}
	role := &hookBatchApplier{inner: inner, hooks: hooks}
	_, err := issueops.ApplySelectiveClose(t.Context(), role, issueops.SelectiveCloseRequest{})
	var unsupported *issueops.ErrUnsupported
	if !errors.As(err, &unsupported) || inner.calls != 0 || len(hooks.completions) != 0 {
		t.Fatalf("err=%v calls=%d hooks=%v", err, inner.calls, hooks.completions)
	}
}
