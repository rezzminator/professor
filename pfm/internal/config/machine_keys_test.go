package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// fixtureEngineAccounts answers engineAccount lookups from a fixed table, never the host's.
func fixtureEngineAccounts(t *testing.T) {
	t.Helper()
	table := map[string]*user.User{
		"root":      {Username: "root", Uid: "0", Gid: "0"},
		"pfm-agent": {Username: "pfm-agent", Uid: "7002", Gid: "7003"},
	}
	t.Cleanup(engineaccount.UseLookup(func(name string) (*user.User, error) {
		if found, ok := table[name]; ok {
			return found, nil
		}
		return nil, user.UnknownUserError(name)
	}))
}

func TestLoadValidatesEngineAccountAndMarshalKeepsIt(t *testing.T) {
	fixtureEngineAccounts(t)
	home := filepath.Join(t.TempDir(), "home")
	for _, tc := range []struct {
		name, json, wantErr, wantAccount string
		wantSource                       Source
		wantMarshal                      string // the key's JSON in Marshal's output, "" when not written
	}{
		{"absent", `{"version":2}`, "<nil>", "", SourceDefault, ""},
		{"empty", `{"version":2,"engineAccount":""}`, "<nil>", "", SourceFile, ""},
		{"account", `{"version":2,"engineAccount":"pfm-agent"}`, "<nil>", "pfm-agent", SourceFile, `"pfm-agent"`},
		{
			"unknown", `{"version":2,"engineAccount":"pfm-no-such-account"}`,
			`config {path}: engineAccount: "pfm-no-such-account" is not a local account: user: unknown user pfm-no-such-account`, "", "", "",
		},
		{
			"root", `{"version":2,"engineAccount":"root"}`,
			`config {path}: engineAccount: "root" is uid 0: the engine never runs as root`, "", "", "",
		},
		{
			"number", `{"version":2,"engineAccount":1002}`,
			"parse config {path} at byte 33: json: cannot unmarshal number into Go struct field rawConfig.engineAccount of type string", "", "", "",
		},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(tc.json), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path, home, nil)
		if gotErr := strings.ReplaceAll(fmt.Sprint(err), path, "{path}"); gotErr != tc.wantErr {
			t.Errorf("%s: Load error = %q, want %q", tc.name, gotErr, tc.wantErr)
			continue
		}
		if err != nil {
			continue
		}
		if got.EngineAccount != tc.wantAccount || got.Source(KeyEngineAccount) != tc.wantSource {
			t.Errorf("%s: EngineAccount = %q source %q, want %q source %q",
				tc.name, got.EngineAccount, got.Source(KeyEngineAccount), tc.wantAccount, tc.wantSource)
		}
		encoded, err := Marshal(got, false)
		if err != nil {
			t.Fatalf("%s: Marshal: %v", tc.name, err)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &top); err != nil {
			t.Fatalf("%s: Marshal wrote %s: %v", tc.name, encoded, err)
		}
		if written := string(top[KeyEngineAccount]); written != tc.wantMarshal {
			t.Errorf("%s: Marshal engineAccount = %s, want %s", tc.name, written, tc.wantMarshal)
		}
	}
}

func TestEngineAccountPairNamesTheAccountAndTheFileOwner(t *testing.T) {
	fixtureEngineAccounts(t)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":2,"engineAccount":"pfm-agent"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, filepath.Join(t.TempDir(), "home"), nil)
	if err != nil {
		t.Fatalf("Load %s: %v", path, err)
	}
	pair, err := loaded.EngineAccountPair("/opt/fixture/pfm")
	if err != nil {
		t.Fatalf("EngineAccountPair: %v", err)
	}
	want := engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003}
	if pair == nil || pair.Account != want || pair.LaunchUID != os.Getuid() || pair.Pfm != "/opt/fixture/pfm" {
		t.Fatalf(
			"EngineAccountPair = %+v, want account %+v launching uid %d pfm /opt/fixture/pfm",
			pair,
			want,
			os.Getuid(),
		)
	}
	loaded.EngineAccount = ""
	if pair, err := loaded.EngineAccountPair("/opt/fixture/pfm"); pair != nil || err != nil {
		t.Fatalf("EngineAccountPair with engineAccount unset = %+v, %v; want nil, nil", pair, err)
	}
	// A pair UseEngineAccount cannot build (its config file gone) refuses every engine start.
	gone := Config{EngineAccount: "pfm-agent", Path: filepath.Join(t.TempDir(), "gone.json")}
	t.Cleanup(gone.UseEngineAccount("/opt/fixture/home/.local/bin/pfm"))
	_, _, err = engineaccount.WrapStart("/opt/fixture/claude", []string{"/opt/fixture/claude"}, nil)
	wantRefusal := "start /opt/fixture/claude: refused, engineAccount names no account to run it as: config " + gone.Path +
		": engineAccount: read the launching user from the file's owner: stat " + gone.Path + ": no such file or directory"
	if fmt.Sprint(err) != wantRefusal {
		t.Fatalf("WrapStart after an unbuildable pair = %v, want %s", err, wantRefusal)
	}
}

// A config that names an engineAccount but does not load refuses every engine start: pfm runs on
// defaults for everything else, never the engine as the launching user.
func TestEngineAccountRefusalWhenTheConfigNamingItDoesNotLoad(t *testing.T) {
	loadErr := errors.New(`config {path}: engineAccount: "root" is uid 0: the engine never runs as root`)
	dir := t.TempDir()
	for _, test := range []struct{ name, content, want string }{
		{"no file", "", "<nil>"},
		{"names no account", `{"version":2,"mystery":1}`, "<nil>"},
		{"names an empty account", `{"version":2,"engineAccount":"","mystery":1}`, "<nil>"},
		{
			"names root", `{"version":2,"engineAccount":"root"}`,
			`engineAccount is set but the config does not load: config {path}: engineAccount: "root" is uid 0: the engine never runs as root`,
		},
		{
			"unparseable, holding the key", `{"version":2,"engineAccount":"pfm-agent"`,
			`engineAccount is set but the config does not load: config {path}: engineAccount: "root" is uid 0: the engine never runs as root`,
		},
		{"unparseable, without the key", `{"version":2`, "<nil>"},
	} {
		path := filepath.Join(dir, strings.ReplaceAll(test.name, " ", "-")+".json")
		if test.content != "" {
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		refusal := engineAccountRefusal(path, loadErr)
		if got := fmt.Sprint(refusal); got != test.want {
			t.Errorf("%s: engineAccountRefusal = %q, want %q", test.name, got, test.want)
		}
		pair, err := Config{engineAccountRefusal: refusal}.EngineAccountPair("/opt/fixture/pfm")
		if err != nil {
			t.Fatalf("%s: EngineAccountPair: %v", test.name, err)
		}
		if (pair != nil) != (refusal != nil) {
			t.Fatalf("%s: EngineAccountPair = %+v with refusal %v", test.name, pair, refusal)
		}
	}
}
