package hookentry

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const shellOMPChat = "019f0000-0000-7000-8000-00000000000a"

// ompLaunch replaces the process replacement and returns what the process became.
func ompLaunch(t *testing.T) (argv, environ *[]string) {
	t.Helper()
	argv, environ = new([]string), new([]string)
	previous := LaunchExec
	LaunchExec = func(path string, words, env []string) error {
		*argv, *environ = append([]string{path}, words...), env
		return nil
	}
	t.Cleanup(func() { LaunchExec = previous })
	return argv, environ
}

// Herdr's restore line of an omp chat pfm holds no seat of is omp's, word for word; any other use is refused.
func TestResumeOMPRunsTheLineAsTypedWithoutASeat(t *testing.T) {
	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	values.Roots = map[pfmengine.ID][]string{pfmengine.OMP: {root}}
	host := &deps.FakeRunner{}
	host.ScriptLookPath("omp", "/opt/omp", nil)
	chat := filepath.Join(root, "sessions", "-x", "2030-01-02T03-04-05-006Z_"+shellOMPChat+".jsonl")
	for _, test := range []struct {
		name string
		args []string
		code int
	}{
		{name: "a chat of no seat", args: []string{"--resume=" + chat}},
		{name: "a file pfm does not know", args: []string{"--resume=/elsewhere/s.jsonl"}},
		{name: "no file", args: []string{"--continue"}, code: 2},
		{name: "more words", args: []string{"--resume=" + chat, "hi"}, code: 2},
	} {
		argv, _ := ompLaunch(t)
		var stdout, stderr bytes.Buffer
		code := herdrShellOMP(t.Context(), test.args, &stdout, &stderr,
			config.Runtime{Paths: values, Config: config.Config{}}, &paths.MapEnv{Values: map[string]string{}}, host)
		want := append([]string{"/opt/omp", "omp"}, test.args...)
		if test.code != 0 {
			want = nil
		}
		if code != test.code || !slices.Equal(*argv, want) || (stderr.Len() != 0) != (test.code != 0) {
			t.Errorf(
				"%s: exit %d, became %q, said %q; want %d, %q",
				test.name,
				code,
				*argv,
				stderr.String(),
				test.code,
				want,
			)
		}
	}
}

// Herdr's omp integration speaks for a pane only with that pane's names and without OMPCODE. A chat's own omp has
// both, started from inside another omp's shell too; one turn of a chat, which has no pane, has none of the names.
func TestOMPSpeaksForItsOwnHerdrPaneAlone(t *testing.T) {
	pane := []string{"HERDR_ENV=1", "HERDR_SOCKET_PATH=/h.sock", "HERDR_PANE_ID=w1:p1"}
	shell := append([]string{"HOME=/h", "OMPCODE=1", "OMP_BASH_SESSION=a@1", "PI_SESSION_ID=a"}, pane...)
	for _, run := range []fleetdb.SeatRun{
		{EnvDelta: true, Env: []string{"PI_CODING_AGENT_DIR=/h/.omp/agent", "HERDR_PANE_ID=w9:p9"}},
		{Env: []string{"HOME=/h", "PI_CODING_AGENT_DIR=/h/.omp/agent"}},
	} {
		got := seatRunEnvironment(run, shell)
		for _, want := range pane {
			if !slices.Contains(got, want) {
				t.Errorf("a native omp chat of %+v starts with %q, want %s", run, got, want)
			}
		}
		if slices.ContainsFunc(got, func(entry string) bool { return strings.HasPrefix(entry, "OMPCODE=") }) ||
			slices.Contains(got, "HERDR_PANE_ID=w9:p9") {
			t.Errorf("a native omp chat of %+v starts with %q: another omp's marker or pane", run, got)
		}
	}

	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := json.Marshal(
		chatrouter.SeatRecipe{Engine: pfmengine.OMP, Binary: "omp", Terminal: spawn.BackendHerdr},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range shell[1:] {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	host := &deps.FakeRunner{}
	host.ScriptLookPath("omp", "/opt/omp", nil)
	argv, environ := ompLaunch(t)
	var stderr bytes.Buffer
	code := seatEngineWith([]string{"-p", "--resume", shellOMPChat, "--", "go on"}, &stderr,
		config.Runtime{Paths: values}, &paths.MapEnv{Values: map[string]string{
			chatrouter.EnvSeatRecipe: string(recipe), paths.EnvCrosschatChat: "chat-1",
			"HERDR_ENV": "1", "HERDR_SOCKET_PATH": "/h.sock", "HERDR_PANE_ID": "w1:p1",
		}}, &adopted{}, host)
	if code != 0 || len(*argv) == 0 {
		t.Fatalf("one turn = %d, became %q, said %q", code, *argv, stderr.String())
	}
	for _, entry := range *environ {
		if strings.HasPrefix(entry, "HERDR_") || strings.HasPrefix(entry, "OMPCODE=") {
			t.Errorf("one turn runs with %s", entry)
		}
	}
}
