package storage

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/steveyegge/beads/issueops"
)

type readyHookBackend struct {
	fakeBatchApplier
	request issueops.ReadyUpdateRequest
	calls   int
}

func (b *readyHookBackend) ApplyReadyUpdate(_ context.Context, r issueops.ReadyUpdateRequest) (issueops.ApplyBatchResult, error) {
	b.request = r
	b.calls++
	return b.result, b.err
}

type oldReadyHookBackend struct{ calls int }

func (b *oldReadyHookBackend) ApplyBatch(context.Context, issueops.ApplyBatchRequest) (issueops.ApplyBatchResult, error) {
	b.calls++
	panic("old batch must not be called")
}

func TestReadyUpdateHookWrapperForwardsAndCompletesOnce(t *testing.T) {
	request := issueops.ReadyUpdateRequest{Actor: "tester", IssueID: "ru-target", ExpectedVersion: 9}
	for _, refuse := range []bool{false, true} {
		hooks := &recordingBatchApplyHooks{}
		inner := &readyHookBackend{fakeBatchApplier: fakeBatchApplier{result: issueops.ApplyBatchResult{Items: []issueops.ItemResult{batchApplyItemResult(issueops.ItemUpdate, "ru-target", true)}}}}
		sentinel := errors.New("commit refused")
		if refuse {
			inner.err = sentinel
			inner.result = issueops.ApplyBatchResult{}
		}
		role := issueops.BatchApplier(&hookBatchApplier{inner: inner, hooks: hooks})
		if _, ok := role.(issueops.ReadyUpdateApplier); !ok {
			t.Fatal("wrapper dropped operation")
		}
		_, err := issueops.ApplyReadyUpdate(t.Context(), role, request)
		if inner.calls != 1 || !reflect.DeepEqual(inner.request, request) {
			t.Fatalf("forwarding: %+v", inner)
		}
		if refuse {
			if !errors.Is(err, sentinel) || len(hooks.completions) != 0 {
				t.Fatalf("rollback hooks=%v err=%v", hooks.completions, err)
			}
		} else if err != nil || !reflect.DeepEqual(hooks.completions, []string{"update:ru-target"}) {
			t.Fatalf("hooks=%v err=%v", hooks.completions, err)
		}
	}
}

func TestReadyUpdateHookWrapperMissingInnerRefusesBeforeMutation(t *testing.T) {
	inner := &oldReadyHookBackend{}
	hooks := &recordingBatchApplyHooks{}
	role := &hookBatchApplier{inner: inner, hooks: hooks}
	_, err := issueops.ApplyReadyUpdate(t.Context(), role, issueops.ReadyUpdateRequest{})
	var unsupported *issueops.ErrUnsupported
	if !errors.As(err, &unsupported) || inner.calls != 0 || len(hooks.completions) != 0 {
		t.Fatalf("err=%v calls=%d hooks=%v", err, inner.calls, hooks.completions)
	}
}
