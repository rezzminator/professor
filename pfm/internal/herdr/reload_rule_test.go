package herdr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

const fixtureRemote = "id = \"claude\"\nversion = 3\n\n[[rules]]\nid = \"working\"\nstate = \"working\"\nregex = ['esc to interrupt']\n"

func TestBuildReloadOverrideGolden(t *testing.T) {
	const marker = "# pfm-managed: Herdr's Claude manifest plus pfm's plugin-reload rule (remote sha256 "
	const tail = "); pfm rebuilds it whenever Herdr's manifest changes, so edits here are lost.\n"
	const rules = "[[rules]]\nid = \"working\"\nstate = \"working\"\nregex = ['esc to interrupt']\n"
	for _, tc := range []struct {
		name, remote, want string
	}{
		{
			"rules after the header", fixtureRemote,
			marker + "6ec83125c0d20d646f96879a16b41e76b9ae63861d26cab1975682d299834bd7" + tail +
				"id = \"claude\"\nversion = 3\n\n" + reloadRule + rules,
		},
		{
			"rules on the first line", rules,
			marker + "046bc8babc3d5167a257bbbf0967ac90ccd81bdb64b899260c292ea832f6a645" + tail + reloadRule + rules,
		},
		{
			"CRLF manifest", strings.ReplaceAll(fixtureRemote, "\n", "\r\n"),
			marker + "b8f89aa766832761b38b35a99a47f998a5cf3a4fc3b23762139d6c7afbb880d4" + tail +
				"id = \"claude\"\nversion = 3\n\n" + reloadRule + rules,
		},
	} {
		built, err := BuildReloadOverride([]byte(tc.remote))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if string(built) != tc.want {
			t.Fatalf("%s: override:\n%s\nwant:\n%s", tc.name, built, tc.want)
		}
	}
	for _, header := range []string{
		"[[rules]]", "  [[rules]]", "\t[[rules]]\t", "[[ rules ]]", "[[\trules\t]]", "[[rules]]  ", "[[rules]] # first", "[[rules]]# first",
		`[["rules"]]`, `[[ "rules" ]]`, `[['rules']]`, "[[\t'rules'\t]] # first",
	} {
		remote := "id = \"claude\"\n" + header + "\nid = \"working\"\n"
		built, err := BuildReloadOverride([]byte(remote))
		if err != nil {
			t.Fatalf("header %q: %v", header, err)
		}
		if _, after, found := strings.Cut(string(built), reloadRule); !found || after != header+"\nid = \"working\"\n" {
			t.Fatalf("header %q: rule not inserted right before it, after the rule: %q", header, after)
		}
	}
	if !strings.Contains(
		reloadRule,
		`regex = ['(?m)^\s*❯ /reload-plugins\s*\n\s*[\x{002A}\x{00B7}\x{2722}\x{2733}\x{2736}\x{273B}\x{273D}]\s+\S.*…']`,
	) {
		t.Fatal("the rule's regex drifted from the one proven on Herdr")
	}
	for name, remote := range map[string]string{
		"no rules":         "id = \"claude\"\n",
		"invalid manifest": "id = \n[[rules]]\nid = \"x\"\n",
		"rulesets table":   "id = \"claude\"\n[[rulesets]]\nid = \"x\"\n",
		"commented header": "id = \"claude\"\n# [[rules]]\n",
		"header in string": "id = \"claude\"\nnote = \"[[rules]]\"\n",
		"single bracket":   "id = \"claude\"\n[rules]\nid = \"x\"\n",
	} {
		if got, err := BuildReloadOverride([]byte(remote)); err == nil {
			t.Fatalf("%s: built %q, want an error", name, got)
		}
	}
}

type reloadRig struct {
	home, override, remote string
	env                    *paths.MapEnv
}

func newReloadRig(t *testing.T) reloadRig {
	t.Helper()
	root := t.TempDir()
	rig := reloadRig{home: root}
	rig.env = &paths.MapEnv{Values: map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(root, "config"), "XDG_STATE_HOME": filepath.Join(root, "state"),
	}}
	rig.override = filepath.Join(root, "config", "herdr", "agent-detection", "claude.toml")
	rig.remote = filepath.Join(root, "state", "herdr", "agent-detection", "remote", "claude.toml")
	return rig
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReloadRuleStatesSyncAndRemove(t *testing.T) {
	built, err := BuildReloadOverride([]byte(fixtureRemote))
	if err != nil {
		t.Fatal(err)
	}
	other := "id = \"claude\"\nversion = 4\n\n[[rules]]\nid = \"a\"\nstate = \"idle\"\nregex = ['x']\n"
	staleBuilt, err := BuildReloadOverride([]byte(other))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		remote       string
		override     string
		wantState    ReloadRuleState
		wantWritten  bool
		wantRemoved  bool
		wantOverride string // after sync
	}{
		{"no remote", "", "", ReloadNoRemote, false, false, ""},
		{"missing", fixtureRemote, "", ReloadMissing, true, true, string(built)},
		{"current", fixtureRemote, string(built), ReloadCurrent, false, true, string(built)},
		{"stale", fixtureRemote, string(staleBuilt), ReloadStale, true, true, string(built)},
		{"foreign", fixtureRemote, "[[rules]]\nid = \"mine\"\n", ReloadForeign, false, false, "[[rules]]\nid = \"mine\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A manifest reload past the 1 s reporter timeout still gets its answer.
			shiftWall(t, -5*time.Second)
			rig := newReloadRig(t)
			if tc.remote != "" {
				writeFile(t, rig.remote, tc.remote)
			}
			if tc.override != "" {
				writeFile(t, rig.override, tc.override)
			}
			var mu sync.Mutex
			var requests []string
			socket := serve(t, func(request string) string {
				mu.Lock()
				requests = append(requests, request)
				mu.Unlock()
				return `{"id":"pfm-reload-agent-manifests","result":{}}`
			})
			rig.env.Values["HERDR_SOCKET_PATH"] = socket
			state, path, err := InspectReloadRule(rig.home, rig.env)
			if err != nil || state != tc.wantState || path != rig.override {
				t.Fatalf("inspect = %v %q %v, want %v %q", state, path, err, tc.wantState, rig.override)
			}
			before, written, err := SyncReloadRule(context.Background(), rig.home, rig.env)
			if err != nil || before != tc.wantState || written != tc.wantWritten {
				t.Fatalf("sync = %v %t %v, want %v %t", before, written, err, tc.wantState, tc.wantWritten)
			}
			got, _ := os.ReadFile(rig.override)
			if string(got) != tc.wantOverride {
				t.Fatalf("override %s:\n%s\nwant:\n%s", rig.override, got, tc.wantOverride)
			}
			wantRequests := 0
			if tc.wantWritten {
				wantRequests = 1
				info, err := os.Stat(rig.override)
				if err != nil || info.Mode().Perm() != 0o644 {
					t.Fatalf("override mode = %v %v, want 0644", info, err)
				}
			}
			if len(requests) != wantRequests ||
				(wantRequests == 1 && requests[0] != `{"id":"pfm-reload-agent-manifests","method":"server.reload_agent_manifests","params":{}}`) {
				t.Fatalf("socket requests = %q, want %d reload", requests, wantRequests)
			}
			requests = nil
			removed, err := RemoveReloadRule(context.Background(), rig.home, rig.env)
			if err != nil || removed != tc.wantRemoved {
				t.Fatalf("remove = %t %v, want %t", removed, err, tc.wantRemoved)
			}
			_, statErr := os.Stat(rig.override)
			if wantGone := tc.wantRemoved || tc.wantOverride == ""; wantGone != os.IsNotExist(statErr) {
				t.Fatalf("override stat after remove = %v, want gone %t", statErr, wantGone)
			}
			if tc.wantRemoved && len(requests) != 1 {
				t.Fatalf("remove sent %q, want one reload", requests)
			}
		})
	}
}

func TestSyncReloadRuleWithoutSocketWritesAndSendFailureSaysSo(t *testing.T) {
	rig := newReloadRig(t)
	writeFile(t, rig.remote, fixtureRemote)
	rig.env.Values["HERDR_SOCKET_PATH"] = filepath.Join(rig.home, "none.sock")
	if _, written, err := SyncReloadRule(context.Background(), rig.home, rig.env); err != nil || !written {
		t.Fatalf("no socket: written=%t err=%v, want a write and no error", written, err)
	}
	// A socket file nothing listens on means no Herdr runs: written, no error.
	rig = newReloadRig(t)
	writeFile(t, rig.remote, fixtureRemote)
	dead := filepath.Join(rig.home, "dead.sock")
	writeFile(t, dead, "")
	rig.env.Values["HERDR_SOCKET_PATH"] = dead
	if _, written, err := SyncReloadRule(context.Background(), rig.home, rig.env); err != nil || !written {
		t.Fatalf("dead socket: written=%t err=%v, want a write and no error", written, err)
	}
	// A Herdr that refuses the reload: the file is written, the error says so.
	rig = newReloadRig(t)
	writeFile(t, rig.remote, fixtureRemote)
	refusing := serve(t, func(string) string {
		return `{"id":"pfm-reload-agent-manifests","error":{"code":"unknown_method","message":"no such method"}}`
	})
	rig.env.Values["HERDR_SOCKET_PATH"] = refusing
	_, written, err := SyncReloadRule(context.Background(), rig.home, rig.env)
	want := rig.override + " is written and Herdr loads it at its next start; telling the running Herdr to reload failed: " +
		"herdr refused server.reload_agent_manifests pfm-reload-agent-manifests: unknown_method: no such method"
	if !written || err == nil || err.Error() != want {
		t.Fatalf("refusing herdr: written=%t err=%v, want %q", written, err, want)
	}
}
