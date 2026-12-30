package agentrole

import (
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestOMPTakesNoRole(t *testing.T) {
	_, composed := ComposeSeatPrompt(pfmengine.OMP, "reviewer", "BODY", "FLEET")
	_, based := BasePrompt(pfmengine.OMP, t.TempDir(), t.TempDir())
	for door, err := range map[string]error{
		"validate": ValidateSeatPromptPolicy(pfmengine.OMP, ""), "compose": composed, "base": based,
	} {
		if !errors.Is(err, action.ErrOMPOwnContext) {
			t.Errorf("%s: %v", door, err)
		}
	}
	if _, _, err := LoadHarnessPromptFor(pfmengine.OMP, "/fixture/prompt.md"); err == nil {
		t.Error("a harness prompt was taken for omp")
	}
}
