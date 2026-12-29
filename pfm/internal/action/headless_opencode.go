package action

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// OpenCodeEffort shares the reasoning-effort vocabulary with Codex. The native
// seat plugin also checks that the resolved OpenCode model provides the variant.
func OpenCodeEffort(effort string) (string, error) {
	if effort == "" {
		return "", nil
	}
	lower := strings.ToLower(effort)
	if _, known := codexEfforts[lower]; !known {
		return "", fmt.Errorf("unknown OpenCode effort %q", effort)
	}
	return lower, nil
}

// PlanOpenCode uses the same launch producer as an interactive fresh seat.
func PlanOpenCode(request HeadlessRequest) (HeadlessPlan, error) {
	if hasNUL(request.PromptChannel) || !utf8.ValidString(request.PromptChannel) {
		return HeadlessPlan{}, errors.New("OpenCode prompt channel requires UTF-8 policy text without NUL")
	}
	if err := validateHeadlessRequest(request); err != nil {
		return HeadlessPlan{}, err
	}
	machine := normalizedMachineConfig(request.Config, request.Home)
	if hasNUL(request.ResumeSessionID) {
		return HeadlessPlan{}, errActionNUL
	}
	mode := workbench.Resume
	if request.ResumeSessionID == "" {
		mode = workbench.New
		if _, found := machine.OpenCodeAccountByID(request.PrimaryAccount); !found {
			return HeadlessPlan{}, fmt.Errorf(
				"requested OpenCode account %d is not in the configured roster",
				request.PrimaryAccount,
			)
		}
	} else if request.Prompt != "" {
		return HeadlessPlan{}, errors.New("initial prompt is not valid for a resumed OpenCode chat")
	}
	launch := openCodeLaunch{
		ID: request.ResumeSessionID, CWD: request.CWD, Prompt: request.Prompt, Home: request.Home, Machine: machine,
	}
	warnings, err := launch.applyWorkbench(mode)
	if err != nil {
		return HeadlessPlan{}, err
	}
	launch.Persona.Model = launch.Persona.ModelOr(request.Model)
	launch.Persona.Effort, err = OpenCodeEffort(launch.Persona.EffortOr(request.Effort))
	if err != nil {
		return HeadlessPlan{}, err
	}
	// A workbench's canonical body already travels through instructions and its
	// seat plugin. Other composed policy is appended beside native/project policy.
	if request.PromptChannel != launch.Persona.Body {
		launch.PromptChannel = request.PromptChannel
	}
	if launch.Persona.Model != "" || launch.Persona.Effort != "" || launch.PromptChannel != "" {
		if err := launch.attachSeatPlugin(); err != nil {
			return HeadlessPlan{}, err
		}
	}
	run, recipe, err := launch.render()
	if err != nil {
		return HeadlessPlan{}, err
	}
	if request.Model != "" {
		recipe.Args = append(recipe.Args, "--model", request.Model)
		run += " --model " + cmdparse.Quote(request.Model)
	}
	return HeadlessPlan{
		Engine:              pfmengine.OpenCode,
		SeatRun:             recipe,
		Run:                 run,
		Binary:              recipe.Binary,
		PromptOnCommandLine: true,
		Warnings:            warnings,
	}, nil
}
