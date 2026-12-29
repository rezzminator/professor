package action

import (
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

func TestHeadlessOpenCodeCarriesReporterAndRejectsUnsupportedPolicy(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: home}}
	request := HeadlessRequest{
		Name:           "RAW",
		CWD:            home,
		Home:           home,
		PrimaryAccount: 1,
		Config:         machine,
		Model:          "openai/gpt-6.1-sol",
		Effort:         "High",
		Prompt:         "Initial task 'quoted'\nnext line",
		PromptChannel:  "Constitution, not the initial task.",
	}
	plan, err := PlanOpenCode(request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(
		lastEnvironmentValueNative(plan.SeatRun.Env, "OPENCODE_CONFIG_CONTENT"),
		"opencode-herdr-plugin.mjs",
	) ||
		!slices.Contains(plan.SeatRun.Args, request.Model) {
		t.Fatalf(
			"OpenCode native policy args=%q reporter=%q",
			plan.SeatRun.Args,
			lastEnvironmentValueNative(plan.SeatRun.Env, "OPENCODE_CONFIG_CONTENT"),
		)
	}
	for key, want := range map[string]string{
		"PFM_OPENCODE_MODEL":   request.Model,
		"PFM_OPENCODE_VARIANT": "high",
		"PFM_OPENCODE_POLICY":  request.PromptChannel,
	} {
		if got := lastEnvironmentValueNative(plan.SeatRun.Env, key); got != want {
			t.Errorf("%s=%q, want %q", key, got, want)
		}
	}
	if !slices.Contains(plan.SeatRun.Args, request.Prompt) || slices.Contains(plan.SeatRun.Args, "--variant") ||
		slices.Contains(plan.SeatRun.Args, request.PromptChannel) {
		t.Fatalf("native prompt/policy argv=%q", plan.SeatRun.Args)
	}
	for _, effort := range []string{"", "turbo"} {
		test := request
		test.Effort = effort
		_, err := PlanOpenCode(test)
		if effort == "" && err != nil ||
			effort != "" && (err == nil || !strings.Contains(err.Error(), "unknown OpenCode effort")) {
			t.Fatalf("effort %q error=%v", effort, err)
		}
	}
	test := request
	test.PromptChannel = "policy\x00invalid"
	if _, err := PlanOpenCode(test); err == nil || !strings.Contains(err.Error(), "prompt channel") {
		t.Fatalf("invalid prompt channel error=%v", err)
	}
}

func TestOpenCodeNativePolicyDoesNotDependOnReporter(t *testing.T) {
	launch := openCodeLaunch{Plugin: "/fixture/seat.mjs", PromptChannel: "Policy only."}
	launch.Persona.Model, launch.Persona.Effort = "openai/gpt-6.1-sol", "high"
	assignments, err := launch.assignments()
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{
		`OPENCODE_CONFIG_CONTENT={"plugin":["file:///fixture/seat.mjs"]}`,
		"PFM_OPENCODE_MODEL=openai/gpt-6.1-sol", "PFM_OPENCODE_VARIANT=high", "PFM_OPENCODE_POLICY=Policy only.",
	} {
		if !slices.Contains(assignments, word) {
			t.Errorf("native assignments lack %q: %q", word, assignments)
		}
	}
	launch.Plugin = ""
	if _, err := launch.assignments(); err == nil ||
		err.Error() != "OpenCode model, effort and prompt channel require the native seat plugin" {
		t.Fatalf("missing delivery mechanism error=%v", err)
	}
}
