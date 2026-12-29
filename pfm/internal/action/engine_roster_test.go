package action

import (
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestCodexLaunchesUseTheSelectedRosterHome(t *testing.T) {
	machine := pfmconfig.Config{
		Version: pfmconfig.Version,
		CodexAccounts: []pfmconfig.CodexAccount{
			{ID: 7, Home: "/codex/one"},
			{ID: 9, Home: "/codex/two", Prefs: &pfmconfig.CodexPrefs{Yolo: false, Binary: "/opt/codex-safe"}},
		},
		Codex:   pfmconfig.CodexPrefs{Yolo: true, Binary: "codex"},
		Sources: map[string]pfmconfig.Source{},
	}

	headless, err := HeadlessRun(HeadlessRequest{
		Engine: pfmengine.Codex, Name: "worker", CWD: "/work/project",
		PrimaryAccount: 9, Config: machine,
	})
	if err != nil {
		t.Fatalf("HeadlessRun() error = %v", err)
	}
	for _, want := range []string{"CODEX_HOME='/codex/two'", "'/opt/codex-safe'", "--sandbox workspace-write"} {
		if !strings.Contains(headless.Run, want) {
			t.Fatalf("headless run %q lacks %q", headless.Run, want)
		}
	}

	first, err := HeadlessRun(HeadlessRequest{
		Engine: pfmengine.Codex, Name: "worker", CWD: "/work/project",
		PrimaryAccount: 7, Config: machine,
	})
	if err != nil {
		t.Fatalf("HeadlessRun() error = %v", err)
	}
	if !strings.Contains(first.Run, "CODEX_HOME='/codex/one'") {
		t.Fatalf("headless run %q lacks the first account's home", first.Run)
	}

	_, err = HeadlessRun(HeadlessRequest{
		Engine: pfmengine.Codex, Name: "worker", CWD: "/work/project",
		PrimaryAccount: 8, Config: machine,
	})
	if err == nil || err.Error() != "requested Codex account 8 is not in the configured roster" {
		t.Fatalf("off-roster error = %v", err)
	}
}
