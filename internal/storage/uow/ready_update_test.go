package uow

import (
	"context"
	"errors"
	"github.com/steveyegge/beads/internal/storage/domain"
	publicops "github.com/steveyegge/beads/issueops"
	"testing"
)

type nilReadyUseCase struct{ domain.IssueUseCase }

func (nilReadyUseCase) ReadyUpdate() (domain.ReadyUpdateFunc, error) { return nil, nil }

type nilReadyUOW struct{ oldSelectiveUOW }

func (*nilReadyUOW) IssueUseCase() domain.IssueUseCase { return nilReadyUseCase{} }

func TestReadyUpdateUOWNilCallableBeforeData(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		uw := &nilReadyUOW{}
		var provider UnitOfWorkProvider = providerFunc(func(context.Context) (UnitOfWork, error) { return uw, nil })
		runner := &notifyRunner{}
		if wrapped {
			provider = NewNotifyingProvider(provider, Sinks{Hook: runner})
		}
		role, err := NewBatchApplier(provider)
		if err != nil {
			t.Fatal(err)
		}
		_, err = publicops.ApplyReadyUpdate(t.Context(), role, publicops.ReadyUpdateRequest{Actor: "tester", IssueID: "ru-target", ExpectedVersion: 1})
		var unsupported *publicops.ErrUnsupported
		if !errors.As(err, &unsupported) || uw.commits != 0 || len(runner.fired) != 0 {
			t.Fatalf("nil callable reached data/commit: err=%v commits=%d hooks=%v", err, uw.commits, runner.fired)
		}
	}
}

func TestReadyUpdateUOWMissingRepositoryBeforeData(t *testing.T) {
	uc := domain.NewIssueUseCase(oldSelectiveRepository{}, nil, nil, nil, nil, nil, nil, nil, nil)
	capability, ok := uc.(domain.ReadyUpdateUseCase)
	if !ok {
		t.Fatal("domain lacks optional accessor")
	}
	admit, err := capability.ReadyUpdate()
	var unsupported *publicops.ErrUnsupported
	if admit != nil || !errors.As(err, &unsupported) {
		t.Fatalf("missing repository support: callable=%v err=%v", admit != nil, err)
	}
}
