package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

const envKey = "HANDOFF_COMPACTION_CEILING_NATIVE"

// chatDuringChange is install's output that plays a chat writing path the
// moment a change line is printed: between pfm's read and its rename.
type chatDuringChange struct {
	out           *bytes.Buffer
	path, content string
	err           error
}

func (chat *chatDuringChange) Write(line []byte) (int, error) {
	if chat.content != "" && bytes.Contains(line, []byte("  change  ")) {
		chat.err = os.WriteFile(chat.path, []byte(chat.content), 0o600)
		chat.content = ""
	}
	if chat.err != nil {
		return 0, chat.err
	}
	return chat.out.Write(line)
}

// pfm owns only the claude.env keys it recorded; a hand edit or a foreign key stays.
func TestEnsureClaudeEnv(t *testing.T) {
	type state struct {
		store     string // ~/.claude/settings.json; "" = absent
		linked    bool   // the seat's settings.json links to the store
		other     string // ~/.cc/9/settings.json, a former primary seat; "" = absent
		ledger    string // the ledger's raw text; "" = absent
		ledgerFor map[string]map[string]string
	}
	for _, test := range []struct {
		name          string
		apply         bool
		uninstall     bool
		env           map[string]string
		given         state
		wantErr       string
		lines         []string // {seat}, {store} and {other} expand
		absent        []string
		wantStore     string // the store's env as JSON; "" = no env key; "-" = byte-identical
		wantOther     string
		wantOwned     map[string]map[string]string // nil = no ledger file
		wantMode      fs.FileMode
		unreadPlugins bool   // the marketplace plugin list fails to read
		chat          string // the store as a chat rewrites it while pfm's change runs; "" = none
	}{
		{
			name: "set through the seat link keeping mode and unowned keys", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{"counter":9007199254740993,"env":{"OTHER":"x"}}`, linked: true},
			lines:     []string{"  change  claude.env: set " + envKey + " in {seat}"},
			wantStore: `{"OTHER":"x","` + envKey + `":"1"}`,
			wantOwned: map[string]map[string]string{"{store}": {envKey: "1"}},
			wantMode:  0o644,
		},
		{
			name: "dry run writes nothing",
			env:  map[string]string{envKey: "1"},
			given: state{
				store: `{"env":{"OTHER":"x"}}`, linked: true,
			},
			lines:     []string{"  change  claude.env: set " + envKey + " in {seat}"},
			wantStore: "-",
		},
		{
			name: "an owned key claude.env dropped is removed", apply: true,
			env: map[string]string{},
			given: state{
				store: `{"env":{"OTHER":"x","` + envKey + `":"1"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines:     []string{"  change  claude.env: remove " + envKey + " in {seat}"},
			wantStore: `{"OTHER":"x"}`,
		},
		{
			name: "the last owned key removed drops env", apply: true,
			env: map[string]string{},
			given: state{
				store: `{"env":{"` + envKey + `":"1"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines:     []string{"  change  claude.env: remove " + envKey + " in {seat}"},
			wantStore: "",
		},
		{
			name: "an owned key changed by hand is left and forgotten", apply: true,
			env: map[string]string{},
			given: state{
				store: `{"env":{"` + envKey + `":"0"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines: []string{
				"  warn    claude.env " + envKey + " in {seat} was changed by hand since pfm set it: left in place, no longer pfm's",
			},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "an owned key retyped as a number is never removed", apply: true,
			env: map[string]string{},
			given: state{
				store: `{"env":{"` + envKey + `":1}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines: []string{
				"  warn    claude.env " + envKey + " in {seat} was changed by hand since pfm set it: left in place, no longer pfm's",
			},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "a removal a chat overtakes by hand during the write is warned, never claimed", apply: true,
			env: map[string]string{},
			given: state{
				store: `{"env":{"` + envKey + `":"1"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			chat: `{"env":{"` + envKey + `":"2"}}`,
			lines: []string{
				"  change  claude.env: remove " + envKey + " in {seat}",
				"  warn    claude.env: {seat} changed while pfm wrote it; written instead: no key changed",
				"  warn    claude.env " + envKey + " in {seat} was changed by hand since pfm set it: left in place, no longer pfm's",
			},
			wantStore: `{"` + envKey + `":"2"}`,
		},
		{
			name: "an unowned key with another value is taken over", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{"env":{"` + envKey + `":0}}`, linked: true},
			lines:     []string{"  change  claude.env: set " + envKey + " in {seat}"},
			wantStore: `{"` + envKey + `":"1"}`,
			wantOwned: map[string]map[string]string{"{store}": {envKey: "1"}},
			wantMode:  0o644,
		},
		{
			name: "an unowned number holding the wanted text stays the user's", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{"env":{"` + envKey + `":1}}`, linked: true},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "an unowned boolean holding the wanted text stays the user's", apply: true,
			env:       map[string]string{envKey: "true"},
			given:     state{store: `{"env":{"` + envKey + `":true}}`, linked: true},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "an unowned number whose text as Claude reads it is wanted stays", apply: true,
			env:       map[string]string{envKey: "1.5"},
			given:     state{store: `{"env":{"` + envKey + `":1.50}}`, linked: true},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "a null log folder is absent and set", apply: true,
			env:       map[string]string{claudelaunch.PluginLogDirEnv: "/logs"},
			given:     state{store: `{"env":{"PLUGIN_LOG_DIR":null}}`, linked: true},
			lines:     []string{"  change  claude.env: set PLUGIN_LOG_DIR in {seat}"},
			absent:    []string{"  skip"},
			wantStore: `{"PLUGIN_LOG_DIR":"/logs"}`,
			wantOwned: map[string]map[string]string{"{store}": {claudelaunch.PluginLogDirEnv: "/logs"}},
			wantMode:  0o644,
		},
		{
			name: "an owned log folder retyped as a number stays owned", apply: true,
			env: map[string]string{claudelaunch.PluginLogDirEnv: "1"},
			given: state{
				store: `{"env":{"PLUGIN_LOG_DIR":1}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {claudelaunch.PluginLogDirEnv: "1"}},
			},
			absent:    []string{"  change  ", "changed by hand", "hand-set"},
			wantStore: "-",
			wantOwned: map[string]map[string]string{"{store}": {claudelaunch.PluginLogDirEnv: "1"}},
		},
		{
			name: "an unowned log folder number holding the wanted text is no conflict", apply: true,
			env:       map[string]string{claudelaunch.PluginLogDirEnv: "1"},
			given:     state{store: `{"env":{"PLUGIN_LOG_DIR":1}}`, linked: true},
			absent:    []string{"  change  ", "hand-set"},
			wantStore: "-",
		},
		{
			name: "an absent settings file is created 0600", apply: true,
			env:       map[string]string{envKey: "1"},
			lines:     []string{"  change  claude.env: set " + envKey + " in {seat}"},
			wantOwned: map[string]map[string]string{"{seatfile}": {envKey: "1"}},
		},
		{
			name: "uninstall removes owned keys and the ledger", apply: true, uninstall: true,
			env: map[string]string{envKey: "1"},
			given: state{
				store: `{"env":{"OTHER":"x","` + envKey + `":"1"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines:     []string{"  change  claude.env: remove " + envKey + " in {store}"},
			wantStore: `{"OTHER":"x"}`,
		},
		{
			name: "unparsable settings fail and stay untouched", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{not json`, linked: true},
			wantErr:   "claude.env: read {seat}",
			wantStore: "-",
		},
		{
			name: "an unreadable ledger fails before any write", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{}`, linked: true, ledger: `{bad`},
			wantErr:   "claude.env: read the ownership ledger",
			wantStore: "-",
		},
		{
			name: "a key no plugin's prefix names warns and is still set", apply: true,
			env:   map[string]string{"NOPE_X": "1", "HANDOFF_COMPACTION": "2"},
			given: state{store: `{}`, linked: true},
			lines: []string{
				"  warn    claude.env NOPE_X: no plugin pfm installs is named by its prefix",
				"  change  claude.env: set HANDOFF_COMPACTION, NOPE_X in {seat}",
			},
			absent:    []string{"claude.env HANDOFF_COMPACTION:"},
			wantStore: `{"NOPE_X":"1","HANDOFF_COMPACTION":"2"}`,
			wantOwned: map[string]map[string]string{"{store}": {"NOPE_X": "1", "HANDOFF_COMPACTION": "2"}},
			wantMode:  0o644,
		},
		{
			name: "the documented plugin log knob is known", apply: true,
			env:       map[string]string{claudelaunch.PluginLogDirEnv: "/logs"},
			given:     state{store: `{}`, linked: true},
			lines:     []string{"  change  claude.env: set PLUGIN_LOG_DIR in {seat}"},
			absent:    []string{"warn"},
			wantStore: `{"PLUGIN_LOG_DIR":"/logs"}`,
			wantOwned: map[string]map[string]string{"{store}": {claudelaunch.PluginLogDirEnv: "/logs"}},
			wantMode:  0o644,
		},
		{
			name: "a chat hand-sets its log folder during another env write", apply: true,
			env:       map[string]string{envKey: "1", claudelaunch.PluginLogDirEnv: "/logs"},
			given:     state{store: `{}`, linked: true},
			chat:      `{"env":{"PLUGIN_LOG_DIR":"/operator-logs"}}`,
			wantStore: `{"PLUGIN_LOG_DIR":"/operator-logs","` + envKey + `":"1"}`,
			wantOwned: map[string]map[string]string{"{store}": {envKey: "1"}},
			wantMode:  0o644,
		},
		{
			name: "a former primary seat's keys are removed", apply: true,
			env: map[string]string{envKey: "1"},
			given: state{
				store: `{}`, linked: true,
				other:     `{"env":{"` + envKey + `":"1"}}`,
				ledgerFor: map[string]map[string]string{"{other}": {envKey: "1"}},
			},
			lines: []string{
				"  change  claude.env: remove " + envKey + " in {other}",
				"  change  claude.env: set " + envKey + " in {seat}",
			},
			wantStore: `{"` + envKey + `":"1"}`,
			wantOther: "",
			wantOwned: map[string]map[string]string{"{store}": {envKey: "1"}},
			wantMode:  0o644,
		},
		{
			name: "a hand-set key holding the wanted value stays the user's", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: `{"env":{"` + envKey + `":"1"}}`, linked: true},
			lines:     []string{"  ok      claude.env: 1 keys in {seat}"},
			absent:    []string{"  change  "},
			wantStore: "-",
		},
		{
			name: "a whitespace-only settings file is an empty env", apply: true,
			env:       map[string]string{envKey: "1"},
			given:     state{store: " \n", linked: true},
			lines:     []string{"  change  claude.env: set " + envKey + " in {seat}"},
			wantStore: `{"` + envKey + `":"1"}`,
			wantOwned: map[string]map[string]string{"{store}": {envKey: "1"}},
			wantMode:  0o644,
		},
		{
			name: "uninstall removing owned keys checks no prefix", apply: true, uninstall: true,
			unreadPlugins: true,
			env:           map[string]string{},
			given: state{
				store: `{"env":{"` + envKey + `":"1"}}`, linked: true,
				ledgerFor: map[string]map[string]string{"{store}": {envKey: "1"}},
			},
			lines:     []string{"  change  claude.env: remove " + envKey + " in {store}"},
			absent:    []string{"prefix was checked"},
			wantStore: "",
		},
		{
			name: "empty claude.env and no ledger read nothing", apply: true,
			env:       map[string]string{},
			given:     state{store: `{not json`, linked: true},
			lines:     []string{"  ok      claude.env: empty, and pfm set no key earlier"},
			wantStore: "-",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude", "settings.json")
			first := filepath.Join(home, ".cc", "1")
			seat := filepath.Join(first, "settings.json")
			other := filepath.Join(home, ".cc", "9", "settings.json")
			makeDirs(t, first)
			if test.given.store != "" {
				writeFixture(t, store, test.given.store)
				must(t, os.Chmod(store, 0o644))
			}
			if test.given.linked {
				must(t, os.Symlink(store, seat))
			}
			if test.given.other != "" {
				writeFixture(t, other, test.given.other)
			}
			expand := func(text string) string {
				return strings.NewReplacer(
					"{seatfile}", seat, "{seat}", seat, "{store}", store, "{other}", other,
				).Replace(text)
			}
			expandOwned := func(owned map[string]map[string]string) map[string]map[string]string {
				if owned == nil {
					return nil
				}
				out := map[string]map[string]string{}
				for path, keys := range owned {
					out[expand(path)] = keys
				}
				return out
			}
			managedRoot := managedRootForHome(home)
			ledgerPath := filepath.Join(managedRoot, claudeEnvOwnershipName)
			switch {
			case test.given.ledger != "":
				writeFixture(t, ledgerPath, test.given.ledger)
			case test.given.ledgerFor != nil:
				writeJSONFile(t, ledgerPath, claudeEnvOwnership{Version: 1, Files: expandOwned(test.given.ledgerFor)})
			}
			before := map[string]string{}
			for _, path := range []string{store, other, ledgerPath} {
				if raw, err := os.ReadFile(path); err == nil {
					before[path] = string(raw)
				}
			}
			var out bytes.Buffer
			stdout := io.Writer(&out)
			if test.chat != "" {
				stdout = &chatDuringChange{out: &out, path: store, content: test.chat}
			}
			inst := &engine{options: Options{
				Home:             home,
				ConfigDir:        filepath.Join(home, ".claude"),
				PrimaryConfigDir: first,
				ClaudePlugins:    pfmconfig.DefaultClaudePlugins(),
				ClaudeEnv:        test.env,
				Stdout:           stdout,
			}, apply: test.apply, managedRoot: managedRoot}
			if test.unreadPlugins {
				inst.options.ClaudePluginsFromCheckout, inst.options.SourceRepo = true, home
				writeFixture(t, filepath.Join(home, ".claude-plugin", "marketplace.json"), "{")
			}
			err := inst.ensureClaudeEnv(test.uninstall)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), expand(test.wantErr)) {
					t.Fatalf("err = %v, want %q\n%s", err, expand(test.wantErr), out.String())
				}
				wantIn(t, out.String(), "  FAIL    ")
			} else if err != nil {
				t.Fatalf("ensureClaudeEnv: %v\n%s", err, out.String())
			}
			for _, line := range test.lines {
				wantIn(t, out.String(), expand(line)+"\n")
			}
			wantNotIn(t, out.String(), test.absent...)
			assertEnv := func(path, want string) {
				t.Helper()
				raw, err := os.ReadFile(path)
				if want == "-" {
					if string(raw) != before[path] {
						t.Fatalf("%s was written: %s", path, raw)
					}
					return
				}
				must(t, err)
				var document map[string]any
				if err := json.Unmarshal(raw, &document); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				env, has := document["env"]
				if want == "" {
					if has {
						t.Fatalf("%s keeps env %v", path, env)
					}
					return
				}
				var wantEnv map[string]any
				must(t, json.Unmarshal([]byte(want), &wantEnv))
				if !reflect.DeepEqual(env, wantEnv) {
					t.Fatalf("%s env = %v, want %v", path, env, wantEnv)
				}
			}
			if test.given.store != "" {
				assertEnv(store, test.wantStore)
				if strings.Contains(before[store], "9007199254740993") &&
					!strings.Contains(readFixture(t, store), "9007199254740993") {
					t.Fatalf("settings lost a number: %s", readFixture(t, store))
				}
			}
			if test.given.other != "" {
				assertEnv(other, test.wantOther)
			}
			if test.given.linked {
				if info, err := os.Lstat(seat); err != nil || info.Mode()&fs.ModeSymlink == 0 {
					t.Fatalf("the seat's settings link was replaced: %v %v", info, err)
				}
			}
			if test.wantMode != 0 {
				if info, err := os.Stat(store); err != nil || info.Mode().Perm() != test.wantMode {
					t.Fatalf("store mode = %v %v, want %v", info, err, test.wantMode)
				}
			}
			if test.given.store == "" && test.apply && test.wantErr == "" {
				info, err := os.Lstat(seat)
				if err != nil || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
					t.Fatalf("created settings = %v %v, want a 0600 file", info, err)
				}
				assertEnv(seat, `{"`+envKey+`":"1"}`)
			}
			raw, err := os.ReadFile(ledgerPath)
			switch want := expandOwned(test.wantOwned); {
			case !test.apply || test.wantErr != "":
				if string(raw) != before[ledgerPath] {
					t.Fatalf("ledger was written: %s", raw)
				}
			case want == nil && len(test.env) > 0 && !test.uninstall:
				var got claudeEnvOwnership
				if err != nil {
					t.Fatalf("target ledger absent: %v", err)
				}
				must(t, json.Unmarshal(raw, &got))
				if got.Target != physicalSettingsPath(seat) || len(got.Files) != 0 {
					t.Fatalf("target-only ledger: %+v", got)
				}
			case want == nil:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("ledger left behind: %s %v", raw, err)
				}
			default:
				var got claudeEnvOwnership
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatalf("ledger: %v %s", err, raw)
				}
				if got.Version != 1 || !reflect.DeepEqual(got.Files, want) {
					t.Fatalf("ledger = %+v, want %v", got, want)
				}
				if info, err := os.Stat(ledgerPath); err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("ledger mode = %v %v", info, err)
				}
			}
			if test.apply && test.wantErr == "" && !test.uninstall {
				out.Reset()
				if err := inst.ensureClaudeEnv(false); err != nil || strings.Contains(out.String(), "  change  ") {
					t.Fatalf("second run err=%v:\n%s", err, out.String())
				}
			}
		})
	}
}

// A chat may write (or create) settings.json between pfm's read and rename.
func TestClaudeEnvEditKeepsAWriteMadeAfterItsRead(t *testing.T) {
	for _, test := range []struct {
		name        string
		given       string // "" = absent
		owned, want map[string]string
		chat        string // "" = the file removed
		wantDoc     string
		wantOwned   map[string]string
	}{
		{
			name:      "an existing file",
			given:     `{"env":{"OTHER":"x"}}`,
			want:      map[string]string{envKey: "1"},
			chat:      `{"env":{"OTHER":"x","CHAT":"y"},"theme":"dark"}`,
			wantDoc:   `{"env":{"CHAT":"y","OTHER":"x","` + envKey + `":"1"},"theme":"dark"}`,
			wantOwned: map[string]string{envKey: "1"},
		},
		{
			name:      "a file created after the read",
			want:      map[string]string{envKey: "1"},
			chat:      `{"theme":"dark"}`,
			wantDoc:   `{"env":{"` + envKey + `":"1"},"theme":"dark"}`,
			wantOwned: map[string]string{envKey: "1"},
		},
		{
			name:      "a file removed after the read",
			given:     `{"env":{"OTHER":"x"}}`,
			want:      map[string]string{envKey: "1"},
			wantDoc:   `{"env":{"` + envKey + `":"1"}}`,
			wantOwned: map[string]string{envKey: "1"},
		},
		{
			name:      "a removal the chat overtook by hand",
			given:     `{"env":{"` + envKey + `":"1"}}`,
			owned:     map[string]string{envKey: "1"},
			chat:      `{"env":{"` + envKey + `":"2"}}`,
			wantDoc:   `{"env":{"` + envKey + `":"2"}}`,
			wantOwned: map[string]string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if test.given != "" {
				writeFixture(t, path, test.given)
			}
			plan, edit, err := planClaudeEnvEdit(path, test.owned, test.want)
			if err != nil || edit == nil {
				t.Fatalf("plan: edit=%v err=%v, want an edit", edit != nil, err)
			}
			// The chat's write, or its removal of the file, lands after pfm's read.
			if test.chat == "" {
				must(t, os.Remove(path))
			} else {
				writeFixture(t, path, test.chat)
			}
			must(t, edit())
			var got, want any
			must(t, json.Unmarshal([]byte(readFixture(t, path)), &got))
			must(t, json.Unmarshal([]byte(test.wantDoc), &want))
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("settings %v, want %v", got, want)
			}
			if !reflect.DeepEqual(plan.owned, test.wantOwned) {
				t.Fatalf("owned %v, want %v", plan.owned, test.wantOwned)
			}
		})
	}
}

// An env that is no longer an object cannot be re-applied: fail, keep the chat's write.
func TestClaudeEnvEditFailsOnAnEnvTheChatBroke(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFixture(t, path, `{"env":{"OTHER":"x"}}`)
	_, edit, err := planClaudeEnvEdit(path, nil, map[string]string{envKey: "1"})
	if err != nil || edit == nil {
		t.Fatalf("plan: edit=%v err=%v, want an edit", edit != nil, err)
	}
	writeFixture(t, path, `{"env":"broken"}`)
	if err := edit(); err == nil || err.Error() != path+": env is not an object" {
		t.Fatalf("edit err = %v, want %q", err, path+": env is not an object")
	}
	wantContent(t, path, `{"env":"broken"}`)
}

func TestClaudeEnvTransactionRejectsConcurrentInstaller(t *testing.T) {
	for _, uninstall := range []bool{false, true} {
		t.Run(fmt.Sprint(uninstall), func(t *testing.T) {
			home := t.TempDir()
			managed := managedRootForHome(home)
			path := filepath.Join(home, ".claude", "settings.json")
			writeFixture(t, path, `{"env":{"OTHER":"keep"}}`)
			writeFixture(t, claudeEnvOwnershipPath(managed), fmt.Sprintf(`{"version":1,"target":%q,"files":{}}`, path))
			lock, err := os.Open(filepath.Dir(managed))
			must(t, err)
			defer func() {
				if err := lock.Close(); err != nil {
					t.Error(err)
				}
			}()
			must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
			inst := &engine{
				options: Options{
					Home:      home,
					ConfigDir: filepath.Dir(path),
					ClaudeEnv: map[string]string{envKey: "1"},
					Stdout:    io.Discard,
				},
				managedRoot: managed,
				apply:       true,
			}
			err = inst.ensureClaudeEnv(uninstall)
			if err == nil || !strings.Contains(err.Error(), "another installer") {
				t.Fatalf("concurrent env transaction was not rejected: %v", err)
			}
			wantContent(t, path, `{"env":{"OTHER":"keep"}}`)
			must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_UN))
			must(t, inst.ensureClaudeEnv(uninstall))
			if !uninstall {
				ledger, err := readClaudeEnvOwnership(managed)
				if err != nil || ledger.Files[path][envKey] != "1" {
					t.Fatalf("ownership lost: %+v, %v", ledger, err)
				}
			} else {
				entries, err := os.ReadDir(managed)
				if err != nil || len(entries) != 0 {
					t.Fatalf(
						"uninstall left ownership artifacts blocking managed-root retirement: %v, %v",
						entries,
						err,
					)
				}
			}
		})
	}
}

func TestClaudeEnvRecordsExplicitInstallTarget(t *testing.T) {
	home := t.TempDir()
	custom := filepath.Join(home, "custom", "settings.json")
	writeFixture(t, custom, `{"env":{"HANDOFF_COMPACTION_CEILING_NATIVE":"1"}}`)
	inst := &engine{
		options: Options{
			Home:      home,
			ConfigDir: filepath.Dir(custom),
			ClaudeEnv: map[string]string{envKey: "1"},
			Stdout:    io.Discard,
		},
		managedRoot: managedRootForHome(home),
		apply:       true,
	}
	must(t, inst.ensureClaudeEnv(false))
	raw, err := os.ReadFile(claudeEnvOwnershipPath(inst.managedRoot))
	var ledger map[string]any
	if err != nil {
		t.Fatalf("install target not recorded: %v", err)
	}
	must(t, json.Unmarshal(raw, &ledger))
	if ledger["target"] != custom {
		t.Fatalf("install target missing: %s", raw)
	}
	if gaps, err := ClaudeEnvGaps(
		inst.managedRoot,
		filepath.Join(home, "primary", "settings.json"),
		inst.options.ClaudeEnv,
	); err != nil ||
		len(gaps) > 0 {
		t.Fatalf("doctor rejected explicit target: %v, %v", gaps, err)
	}
}
