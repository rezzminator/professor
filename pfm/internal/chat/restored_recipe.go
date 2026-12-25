package chat

import (
	"errors"
	"io"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// restoredRecipe is the structured resume recipe of a chat no seat holds,
// built for its engine from the current config with its folder's persona: its
// workbench's prompt and tier, its managed root's settings.
func restoredRecipe(
	row compose.Row,
	id string,
	account int,
	runtime config.Runtime,
	stderr io.Writer,
) (*fleetdb.SeatRun, error) {
	if runtime.ConfigError != nil {
		return nil, notRendered(row.Name, runtime.ConfigError)
	}
	engineID := compose.EngineForKind(row.Kind)
	var recipe *fleetdb.SeatRun
	var persona workbench.Persona
	if engineID != pfmengine.OpenCode { // its plan reads the persona itself
		var warnings []string
		var err error
		persona, warnings, err = action.LaunchPersona(row.CWD, runtime.Paths.Home, engineID, workbench.Resume)
		if err != nil {
			return nil, notRendered(row.Name, err)
		}
		if engineID == pfmengine.Codex {
			warnings = append(warnings, action.PersonaMirror(persona, engineID, runtime.Paths.Home, nil)...)
		}
		launchnotice.Print(stderr, "pfm chat open", warnings)
	}
	switch engineID {
	case pfmengine.Claude:
		spawnPlan := action.ClaudeSpawn{
			Purpose:        action.PurposeResume,
			Home:           runtime.Paths.Home,
			Account:        account,
			Cache1H:        &row.C1H,
			Resume:         id,
			Machine:        runtime.Config,
			PromptFile:     persona.Prompt,
			Model:          persona.Model,
			Effort:         persona.Effort,
			Envs:           persona.Envs,
			ClaudeSettings: persona.ClaudeSettings,
			Dir:            row.CWD,
		}
		run, err := spawnPlan.SeatRun(row.CWD)
		if err != nil {
			return nil, notRendered(row.Name, err)
		}
		recipe = &run
	default:
		plan, err := action.PlanSeat(
			action.HeadlessRequest{
				Engine:          engineID,
				ResumeSessionID: id,
				Name:            row.Name,
				CWD:             row.CWD,
				Home:            runtime.Paths.Home,
				PrimaryAccount:  account,
				Config:          runtime.Config,
				Model:           persona.Model,
				Effort:          persona.Effort,
				PromptChannel:   persona.Body,
				Envs:            persona.Envs,
			},
		)
		if err != nil {
			return nil, notRendered(row.Name, err)
		}
		plan.Report(stderr, "pfm chat open")
		recipe = plan.SeatRun
	}
	if recipe == nil {
		return nil, errors.New("restored engine has no structured resume recipe")
	}
	return recipe, nil
}
