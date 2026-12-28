package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestPrimaryAccountWithoutRecordedPrimary(t *testing.T) {
	home := t.TempDir()
	values := paths.Values{Home: home, StateDB: filepath.Join(home, "pfm.db")}
	state := fleetdb.OpenSharedState(context.Background(), values)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(values.StateDB); err != nil {
		t.Fatal(err)
	}
	machine := config.Config{Accounts: []config.Account{{ID: 7}, {ID: 1}}}
	if got, err := PrimaryAccount(values, machine); got != 1 || err != nil {
		t.Fatalf("PrimaryAccount() = %d, %v, want 1, nil", got, err)
	}
}

// TestPrimaryAccountGoesThroughTheStateStore fixtures the OUTCOME of a picker
// account change: the shared store validates the roster and mirrors the choice
// into ~/.claude-primary for the statusline.
func TestPrimaryAccountGoesThroughTheStateStore(t *testing.T) {
	home := t.TempDir()
	values := paths.Values{
		Home:    home,
		StateDB: filepath.Join(home, ".local", "state", "pfm", "pfm.db"),
	}
	machine := config.Defaults(home, []string{
		filepath.Join(home, ".cc", "1", "projects"),
		filepath.Join(home, ".cc", "2", "projects"),
		filepath.Join(home, ".cc", "3", "projects"),
	})
	// crosschat's settings as install wrote them follow the choice; none are made where none are.
	settings := paths.CrosschatSettings(paths.OSEnv{}, home)
	if err := atomicfile.Write(
		settings,
		[]byte(`{"engines":{"claude":{"homes":{"1":"/old"},"default":"1"}}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := SetPrimaryAccount(values, machine, 3); err != nil {
		t.Fatalf("SetPrimaryAccount() = %v", err)
	}
	var written struct {
		Engines map[string]struct {
			Homes   map[string]string
			Default string
		}
	}
	if raw, err := os.ReadFile(settings); err != nil || json.Unmarshal(raw, &written) != nil ||
		written.Engines["claude"].Default != "3" ||
		written.Engines["claude"].Homes["3"] != filepath.Join(home, ".cc", "3") {
		t.Fatalf("crosschat's settings after the choice = %s, %v; want account 3 the default", raw, err)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if got, err := PrimaryAccount(values, machine); got != 3 || err != nil {
		t.Fatalf("PrimaryAccount() = %d, %v", got, err)
	}
	content, err := os.ReadFile(filepath.Join(home, ".claude-primary"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "3\n" {
		t.Fatalf("primary mirror = %q", content)
	}

	if err := SetPrimaryAccount(values, machine, 4); err == nil {
		t.Fatal("off-roster account accepted")
	}

	// An unavailable database degrades to the mirror, so account selection is
	// never down because the durable store cannot open.
	bare := t.TempDir()
	blocked := filepath.Join(bare, "blocked")
	if err := os.WriteFile(blocked, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	bareValues := paths.Values{
		Home:    bare,
		StateDB: filepath.Join(blocked, "pfm.db"),
	}
	if err := SetPrimaryAccount(bareValues, machine, 2); err != nil {
		t.Fatalf("fallback SetPrimaryAccount() = %v", err)
	}
	if _, err := os.Stat(settings); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a machine without crosschat's settings got some: %v", err)
	}
	if got, err := PrimaryAccount(bareValues, machine); got != 2 || err != nil {
		t.Fatalf("fallback PrimaryAccount() = %d, %v", got, err)
	}
	// A stale file naming a retired account reads back as the first account.
	if err := os.WriteFile(
		filepath.Join(bare, ".claude-primary"),
		[]byte("4\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if got, err := PrimaryAccount(bareValues, machine); got != 1 || err != nil {
		t.Fatalf("off-roster file PrimaryAccount() = %d, %v", got, err)
	}
}

// TestCurrentSocketReadsTheCallersOwnTmuxServer pins the $TMUX parse: the
// socket path is the first comma field, and outside tmux there is no socket.
func TestCurrentSocketReadsTheCallersOwnTmuxServer(t *testing.T) {
	for _, test := range []struct{ tmux, want string }{
		{"/tmp/tmux-501/cc-7,12345,0", "cc-7"},
		{"/tmp/tmux-501/vsct", "vsct"},
		{"", ""},
	} {
		t.Setenv("TMUX", test.tmux)
		if got := CurrentSocket(); got != test.want {
			t.Errorf("CurrentSocket() with TMUX=%q = %q, want %q", test.tmux, got, test.want)
		}
	}
}

func TestClaudeSeatsKeepConfiguredDirs(t *testing.T) {
	seats := claudeSeats([]config.Account{{ID: 2, ConfigDir: "/x/seat"}})
	if len(seats) != 1 || seats[0].Account != 2 || seats[0].ConfigDir != "/x/seat" {
		t.Fatalf("claudeSeats() = %#v", seats)
	}
	first := claudeSeats([]config.Account{{ID: 1, ConfigDir: "/x/seat"}})
	if len(first) != 1 || first[0].Account != 1 || first[0].ConfigDir != "/x/seat" {
		t.Fatalf("account one claudeSeats() = %#v, want its configured dir", first)
	}
	codex := codexAccountRoots([]config.CodexAccount{{ID: 1, Home: "/x/codex"}})
	if len(codex) != 1 || codex[0].Account != 1 || codex[0].Path != "/x/codex" {
		t.Fatalf("codexAccountRoots() = %#v", codex)
	}
}
