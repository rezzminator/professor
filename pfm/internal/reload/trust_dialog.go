package reload

import (
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// trustDialogError is the refusal for a reborn pane held at Claude Code's
// folder-trust dialog: on its "No, exit" row an Enter would exit the chat, and
// trusting a folder or repository is the human's decision.
func trustDialogError(pane string) error {
	return fmt.Errorf(
		"reload --then: pane %s is held at Claude Code's folder-trust dialog; "+
			"pfm pressed nothing (Enter there selects \"No, exit\"); "+
			"attach it and choose %s",
		pane,
		pfmengine.ClaudeTrustYesOption,
	)
}
