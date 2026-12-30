package seatrecipe

import (
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// Who wins a chat's tier: the request, then a switch made in the chat, then
// the workbench's current word, then the saved launch.
func TestKeepChoicesRanksWhoNamedTheTier(t *testing.T) {
	saved := fleetdb.SeatRun{Args: []string{"--model", "opus", "--effort", "max"}}
	bench := workbench.Persona{Model: "haiku", Effort: "low"}
	switched := seatTier{"claude-sonnet-5-5", "high"}
	for _, tc := range []struct {
		name    string
		typed   seatTier
		persona workbench.Persona
		now     seatTier
		want    seatTier
	}{
		{name: "saved", want: seatTier{"opus", "max"}},
		{name: "same tier now", now: seatTier{"claude-opus-5-5", "max"}, want: seatTier{"opus", "max"}},
		{name: "workbench", persona: bench, want: seatTier{"haiku", "low"}},
		{name: "switched", now: switched, want: switched},
		{name: "switched under a workbench", persona: bench, now: switched, want: switched},
		{name: "typed", typed: seatTier{"fable", "xhigh"}, persona: bench, now: switched, want: seatTier{"fable", "xhigh"}},
		{name: "model typed", typed: seatTier{model: "fable"}, now: switched, want: seatTier{"fable", "high"}},
	} {
		request := Request{
			Engine: pfmengine.Claude,
			Model:  tc.typed.model,
			Effort: tc.typed.effort,
		}.withPersona(
			tc.persona,
		)
		got, err := keepChoices(request, saved, tc.now, io.Discard)
		if err != nil || got.Model != tc.want.model || got.Effort != tc.want.effort {
			t.Errorf("%s: %s/%s, %v, want %+v", tc.name, got.Model, got.Effort, err, tc.want)
		}
	}
}

// A restored omp chat starts with the cache it was last started with, and with none where it had none.
func TestARestoredOMPChatKeepsItsCacheChoice(t *testing.T) {
	home := t.TempDir()
	agent := filepath.Join(home, ".omp", "agent")
	machine := pfmconfig.Defaults(home, nil)
	machine.OMPAccounts = []pfmconfig.OMPAccount{{ID: 1, Home: agent}}
	runtime := pfmconfig.Runtime{Paths: paths.Values{Home: home}, Config: machine}
	seat := fleetdb.Seat{SeatID: "seat", Name: "desk", Engine: string(pfmengine.OMP), SessionID: "session"}
	for _, kept := range [][]string{{"PI_CACHE_RETENTION=short"}, {"PI_CACHE_RETENTION=long"}, nil} {
		saved := fleetdb.SeatRun{
			Binary: "/opt/omp", CWD: t.TempDir(), Env: append([]string{"PI_CODING_AGENT_DIR=" + agent}, kept...),
		}
		run, err := RestoredSeatRun(t.Context(), runtime, seat, saved, false, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		got := slices.DeleteFunc(slices.Clone(run.Env), func(entry string) bool {
			return !strings.HasPrefix(entry, "PI_CACHE_RETENTION=")
		})
		if !slices.Equal(got, kept) {
			t.Errorf("saved with %q, restored with %q", kept, got)
		}
	}
}

// A restore holds the chat to its saved permissions; a reload, a person's own
// act, takes the config's.
func TestOnlyARestoreCapsPermissions(t *testing.T) {
	home := t.TempDir()
	binary := home + "/claude"
	if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	machine := pfmconfig.Defaults(home, nil)
	machine.Accounts, machine.Claude.Binary = nil, binary
	runtime := pfmconfig.Runtime{Paths: paths.Values{Home: home}, Config: machine}
	seat := fleetdb.Seat{SeatID: "seat", Name: "desk", Engine: string(pfmengine.Claude), SessionID: "session"}
	// The skill the user chose in the chat's own folder is left to that folder's settings.
	folder := t.TempDir()
	if err := atomicfile.Write(filepath.Join(folder, ".claude", "settings.local.json"),
		[]byte(`{"skillOverrides":{"init":"on"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skills, _ := claudelaunch.EffectiveSettings(nil)["skillOverrides"].(map[string]any)
	if skills["init"] != "name-only" || skills["loop"] != "name-only" {
		t.Fatalf("shipped skillOverrides = %v, want init and loop by name only", skills)
	}
	delete(skills, "init")
	saved := fleetdb.SeatRun{
		Binary: binary,
		CWD:    folder,
		Args:   []string{"--permission-mode", "plan"},
		Env:    []string{"CLAUDE_CONFIG_DIR=" + home},
	}
	restored, err := RestoredSeatRun(t.Context(), runtime, seat, saved, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{
		Engine:      pfmengine.Claude,
		SessionID:   seat.SessionID,
		CWD:         folder,
		Home:        home,
		Machine:     machine,
		seatChoices: seatChoices{configDir: home},
	}
	_, reloaded, err := renderSeatRun(t.Context(), runtime, request, seat, saved, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		run  fleetdb.SeatRun
		want []string
	}{
		"restore": {restored, []string{"--permission-mode", "plan"}},
		"reload":  {reloaded, []string{"--allow-dangerously-skip-permissions", "--dangerously-skip-permissions"}},
	} {
		parsed, err := claudelaunch.Parse(append([]string{tc.run.Binary}, tc.run.Args...))
		if err != nil {
			t.Fatal(err)
		}
		if tail := tc.run.Args[len(tc.run.Args)-2:]; !slices.Equal(tail, tc.want) ||
			(parsed.PermissionMode == "plan") != (name == "restore") {
			t.Errorf("%s argv = %q, want it to end on %q", name, tc.run.Args, tc.want)
		}
		var settings struct {
			SkillOverrides map[string]any `json:"skillOverrides"`
		}
		payload := tc.run.Args[slices.Index(tc.run.Args, "--settings")+1]
		if err := json.Unmarshal([]byte(payload), &settings); err != nil {
			t.Fatalf("%s: %v in %q", name, err, payload)
		}
		if !reflect.DeepEqual(settings.SkillOverrides, skills) {
			t.Errorf("%s skillOverrides = %v, want %v", name, settings.SkillOverrides, skills)
		}
	}
}
