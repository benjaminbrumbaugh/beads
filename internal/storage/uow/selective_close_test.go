package uow

import (
	"context"
	"errors"
	"testing"

	"github.com/steveyegge/beads/internal/storage/domain"
	publicops "github.com/steveyegge/beads/issueops"
)

// An old in-memory use case deliberately panics if any row method is reached.
// This pins unsupported-before-mutation on both plain and notifying UOW paths.
type oldSelectiveUseCase struct{ domain.IssueUseCase }
type oldSelectiveUOW struct {
	UnitOfWork
	commits int
}

func (u *oldSelectiveUOW) IssueUseCase() domain.IssueUseCase { return oldSelectiveUseCase{} }
func (u *oldSelectiveUOW) LabelUseCase() domain.LabelUseCase { return struct{ domain.LabelUseCase }{} }
func (u *oldSelectiveUOW) DependencyUseCase() domain.DependencyUseCase {
	return struct{ domain.DependencyUseCase }{}
}
func (u *oldSelectiveUOW) Close(context.Context)                {}
func (u *oldSelectiveUOW) Commit(context.Context, string) error { u.commits++; return nil }

func TestSelectiveCloseUOWMissingDomainCapabilityBeforeMutation(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		uw := &oldSelectiveUOW{}
		var provider UnitOfWorkProvider = providerFunc(func(context.Context) (UnitOfWork, error) { return uw, nil })
		runner := &notifyRunner{}
		if wrapped {
			provider = NewNotifyingProvider(provider, Sinks{Hook: runner})
		}
		role, err := NewBatchApplier(provider)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := role.(publicops.SelectiveCloseApplier); !ok {
			t.Fatal("UOW role dropped operation")
		}
		_, err = publicops.ApplySelectiveClose(t.Context(), role, publicops.SelectiveCloseRequest{Actor: "tester", IssueID: "sc-target", ExpectedVersion: 1})
		var unsupported *publicops.ErrUnsupported
		if !errors.As(err, &unsupported) || uw.commits != 0 || len(runner.fired) != 0 {
			t.Fatalf("wrapped=%v err=%v commits=%d hooks=%v", wrapped, err, uw.commits, runner.fired)
		}
	}
}

// The accessor exists but supplies no callable; all promoted data methods panic.
type nilSelectiveUseCase struct{ domain.IssueUseCase }

func (nilSelectiveUseCase) SelectiveClose() (domain.SelectiveCloseFunc, error) { return nil, nil }

type nilSelectiveUOW struct{ oldSelectiveUOW }

func (*nilSelectiveUOW) IssueUseCase() domain.IssueUseCase { return nilSelectiveUseCase{} }

func TestSelectiveCloseUOWNilCallableBeforeMutation(t *testing.T) {
	for _, name := range []string{"plain", "notifying"} {
		t.Run(name, func(t *testing.T) {
			uw := &nilSelectiveUOW{}
			runner := &notifyRunner{}
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("data method reached before capability refusal: %v", p)
				}
				if uw.commits != 0 || len(runner.fired) != 0 {
					t.Errorf("commits=%d hooks=%v", uw.commits, runner.fired)
				}
			}()
			var provider UnitOfWorkProvider = providerFunc(func(context.Context) (UnitOfWork, error) { return uw, nil })
			if name == "notifying" {
				provider = NewNotifyingProvider(provider, Sinks{Hook: runner})
			}
			role, err := NewBatchApplier(provider)
			if err != nil {
				t.Fatal(err)
			}
			_, err = publicops.ApplySelectiveClose(t.Context(), role, publicops.SelectiveCloseRequest{Actor: "tester", IssueID: "sc-target", ExpectedVersion: 1})
			var unsupported *publicops.ErrUnsupported
			if !errors.As(err, &unsupported) {
				t.Fatalf("expected typed unsupported, got %v", err)
			}
		})
	}
}

type oldSelectiveRepository struct{ domain.IssueSQLRepository }

func TestSelectiveCloseUOWMissingRepositoryCapabilityBeforeMutation(t *testing.T) {
	// Every promoted row method panics: capability discovery must return before
	// attempting a version read, metadata mutation, or unchecked close.
	uc := domain.NewIssueUseCase(oldSelectiveRepository{}, nil, nil, nil, nil, nil, nil, nil, nil)
	capability, ok := uc.(domain.SelectiveCloseUseCase)
	if !ok {
		t.Fatal("concrete domain use case lost its optional accessor")
	}
	close, err := capability.SelectiveClose()
	var unsupported *publicops.ErrUnsupported
	if close != nil || !errors.As(err, &unsupported) {
		t.Fatalf("missing repository support: close present=%v err=%v", close != nil, err)
	}
}
