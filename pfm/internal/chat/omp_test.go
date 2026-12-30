package chat

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const ompChat = "019f0000-0000-7000-8000-00000000000a"

func writeOMPChat(t *testing.T, root, body string) string {
	t.Helper()
	path := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+ompChat+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	header := `{"type":"session","id":"` + ompChat + `","cwd":"/fixture"}` + "\n"
	if err := os.WriteFile(path, []byte(header+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A restored omp chat keeps its account, tier, extension and restrictions, resumes when it has a session file and starts again
// under its own id when it has none; nothing else of the saved line comes back.
func TestNativeLaunchOfAnOMPChat(t *testing.T) {
	for _, prompted := range []bool{true, false} {
		home := t.TempDir()
		root := filepath.Join(home, ".omp", "agent")
		runtime := config.Runtime{
			Paths:  paths.Values{Home: home, Roots: map[pfmengine.ID][]string{pfmengine.OMP: {root}}},
			Config: currentMachine(t, home),
		}
		runtime.Config.OMPAccounts = []config.OMPAccount{{ID: 1, Home: root}}
		flag := "--session-id"
		if prompted {
			writeOMPChat(t, root, "")
			flag = "--resume"
		}
		saved := fleetdb.SeatRun{
			Binary: "/fixture/omp", CWD: filepath.Join(home, "work"), Env: []string{"PI_CODING_AGENT_DIR=" + root},
			Args: []string{
				"--session-id",
				ompChat,
				"--model",
				"lab/large",
				"--thinking",
				"high",
				"-e",
				"/x/omp.js",
				"--approval-mode=always-ask",
				"--untrusted-project",
				"--max-cost",
				"5",
				"--no-lsp",
				"--",
				"the birth prompt",
			},
		}
		run, fresh, err := nativeLaunch(t.Context(), runtime, saved,
			fleetdb.Seat{SeatID: "seat", Engine: string(pfmengine.OMP), SessionID: ompChat}, os.Stderr)
		want := []string{
			flag, ompChat, "--model", "lab/large", "--thinking", "high", "-e", "/x/omp.js",
			"--approval-mode", "always-ask", "--untrusted-project", "--max-cost", "5",
		}
		if err != nil || fresh == prompted || !slices.Equal(run.Args, want) || run.Binary != saved.Binary {
			t.Errorf("prompted %v: %s %q fresh=%v, %v; want %q", prompted, run.Binary, run.Args, fresh, err, want)
		}

		saved.Args = []string{"--session-id", ompChat, "--approval-mode"}
		_, _, err = nativeLaunch(t.Context(), runtime, saved,
			fleetdb.Seat{SeatID: "seat", Engine: string(pfmengine.OMP), SessionID: ompChat}, os.Stderr)
		refusal := `chat "` + ompChat + `": its launch cannot be rendered from the current config: ` +
			"the chat would come back with more permission than it had: " +
			"the saved launch restricts the chat by --approval-mode without its value"
		if err == nil || err.Error() != refusal {
			t.Errorf("prompted %v: a restriction without its value: %v, want %q", prompted, err, refusal)
		}
	}
}
