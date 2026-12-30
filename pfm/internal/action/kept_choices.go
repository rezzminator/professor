package action

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// PlanSeat synthesizes the Codex, OpenCode or omp launch a native seat runs, for the
// callers that reopen a chat rather than start a headless one.
func PlanSeat(request HeadlessRequest) (HeadlessPlan, error) {
	switch request.Engine {
	case pfmengine.Codex:
		return PlanCodex(request)
	case pfmengine.OpenCode:
		return PlanOpenCode(request)
	case pfmengine.OMP:
		return PlanOMP(request)
	}
	return HeadlessPlan{}, fmt.Errorf("engine %s has no native seat plan", request.Engine)
}

// CodexKeptChoices reads a recorded Codex argv for what a relaunch rendered
// from the current config keeps: the tier and the developer instructions the
// words of CodexArgs carry. The sandbox posture is the config's, a bare word the
// session or the birth prompt; dropped names every other flag.
func CodexKeptChoices(args []string) (model, effort, instructions string, dropped []string) {
	const effortKey, instructionsKey = "model_reasoning_effort", "developer_instructions"
	for index := 0; index < len(args) && args[index] != "--"; index++ {
		flag := args[index]
		switch flag {
		case codexModelFlag, "-c", codexSandboxFlag:
			if index+1 == len(args) {
				return model, effort, instructions, dropped
			}
			index++
		case pfmengine.CodexNoDaemon, CodexBypassFlag, "--full-auto":
			continue
		default:
			if strings.HasPrefix(flag, "-") {
				dropped = append(dropped, claudelaunch.NotKept(flag))
			}
			continue
		}
		if flag == codexModelFlag {
			model = args[index]
		}
		if flag != "-c" {
			continue
		}
		switch key, value, _ := strings.Cut(args[index], "="); key {
		case effortKey:
			effort = strings.Trim(value, `"`)
		case instructionsKey:
			body := strings.TrimSuffix(strings.TrimPrefix(value, "\"\"\"\n"), `"""`)
			instructions = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(body)
		default:
			dropped = append(dropped, claudelaunch.NotKept(flag+" "+key))
		}
	}
	return model, effort, instructions, dropped
}

// CapCodexPosture is rendered, a relaunch's Codex argv from the current config,
// holding the chat to the permissions it had: it bypasses only when saved, the
// chat's last argv, did too, and a sandbox the person chose that no config
// renders stays, a wider one than the config's only under a config that bypasses.
func CapCodexPosture(saved, rendered []string) []string {
	bypassed, sandbox := false, codexSandboxWorkspace
	for index := 0; index < len(saved) && saved[index] != "--"; index++ {
		switch saved[index] {
		case CodexBypassFlag:
			bypassed = true
		case codexModelFlag, "-c":
			index++
		case codexSandboxFlag:
			if index+1 < len(saved) {
				index++
				sandbox = saved[index]
			}
		}
	}
	configured := codexAutonomyArgs(true)
	yolo := len(rendered) >= len(configured) && slices.Equal(rendered[:len(configured)], configured)
	if !yolo {
		configured = codexAutonomyArgs(false)
	}
	if yolo && bypassed || !yolo && (bypassed || sandbox != "read-only") {
		return rendered
	}
	return slices.Concat([]string{pfmengine.CodexNoDaemon, codexSandboxFlag, sandbox}, rendered[len(configured):])
}

// The variables an OpenCode launch carries its chosen tier and policy text in.
const (
	openCodeModelEnv   = "PFM_OPENCODE_MODEL"
	openCodeVariantEnv = "PFM_OPENCODE_VARIANT"
	openCodePolicyEnv  = "PFM_OPENCODE_POLICY"
)

// OpenCodeKeptChoices reads a recorded OpenCode environment for what a relaunch
// rendered from the current config keeps.
func OpenCodeKeptChoices(env []string) (model, effort, policy string) {
	for _, entry := range env {
		switch name, value, _ := strings.Cut(entry, "="); name {
		case openCodeModelEnv:
			model = value
		case openCodeVariantEnv:
			effort = value
		case openCodePolicyEnv:
			policy = value
		}
	}
	return model, effort, policy
}
