package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestCodexLoginError(t *testing.T) {
	for _, tc := range []struct {
		name, auth, config, want string
		authDirectory, prefix    bool
		loggedOut                bool
	}{
		{name: "subscription tokens", auth: `{"tokens":{"access_token":"a","account_id":"b"}}`},
		{name: "API-key login", auth: `{"OPENAI_API_KEY":"sk-fixture","tokens":null}`},
		{name: "keyring store", config: `cli_auth_credentials_store = "keyring"`},
		{name: "auto store", config: `cli_auth_credentials_store = "auto"`},
		{
			name:      "file store, no auth.json",
			config:    `cli_auth_credentials_store = "file"`,
			loggedOut: true,
		},
		{name: "nothing there", loggedOut: true},
		{
			name:      "blank shapes",
			auth:      `{"OPENAI_API_KEY":"  ","tokens":{"access_token":"a"}}`,
			loggedOut: true,
		},
		{
			name:      "keyring store, auth.json present without login",
			auth:      `{}`,
			config:    `cli_auth_credentials_store = "keyring"`,
			loggedOut: true,
		},
		{
			name: "corrupt auth.json",
			auth: `{`,
			want: "parse {home}/auth.json: unexpected end of JSON input",
		},
		{
			name:          "unreadable auth.json",
			authDirectory: true,
			want:          "read {home}/auth.json: ",
			prefix:        true,
		},
		{
			name:   "corrupt config.toml",
			config: `cli_auth_credentials_store = `,
			want:   "parse {home}/config.toml: ",
			prefix: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			authPath := filepath.Join(home, "auth.json")
			if tc.authDirectory {
				mkdir(t, authPath)
			} else if tc.auth != "" {
				writeFile(t, authPath, tc.auth)
			}
			if tc.config != "" {
				writeFile(t, filepath.Join(home, "config.toml"), tc.config)
			}

			want := strings.ReplaceAll(tc.want, "{home}", home)
			if tc.loggedOut {
				want = authPath +
					" must contain tokens.access_token with tokens.account_id, or OPENAI_API_KEY — run codex login"
			}
			err := CodexLoginError(home)
			got := errText(err)
			matches := got == want
			if tc.prefix {
				matches = strings.HasPrefix(got, want)
			}
			if !matches || errors.Is(err, ErrCodexLoggedOut) != tc.loggedOut {
				t.Fatalf("CodexLoginError() = %v, loggedOut=%t; want %q, prefix=%t, loggedOut=%t",
					err, errors.Is(err, ErrCodexLoggedOut), want, tc.prefix, tc.loggedOut)
			}
		})
	}
}

// jailedOpenCode is an empty OpenCode data root named by its override.
func jailedOpenCode(t *testing.T) string {
	t.Helper()
	root := mkdir(t, filepath.Join(t.TempDir(), "opencode"))
	t.Setenv("PFM_OPENCODE_ROOT", root)
	return root
}

func TestDefaultsDiscoversOpenCodeSubscriptionAuthFromJailedRoot(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	root := jailedOpenCode(t)
	writeFile(t, filepath.Join(root, "auth.json"), `{"tokens":{"access_token":"subscription-fixture"}}`)
	got := Defaults(home, nil)
	wantEqual(t, "OpenCodeAccounts", got.OpenCodeAccounts, []OpenCodeAccount{{ID: 1, Home: root}})
	wantEqual(t, "OpenCode engines", got.Engines()[pfmengine.OpenCode], 1)
	if got.Source("ask.opencode.model") != SourceDefault || got.Ask.PrefsFor(pfmengine.OpenCode).Model == "" {
		t.Fatalf("OpenCode ask defaults/source = %#v/%q", got.Ask.Prefs, got.Source("ask.opencode.model"))
	}
}

// No store means no account. A DIRECTORY named opencode.db or auth.json is not a store.
func TestDefaultsDoesNotInventAnOpenCodeAccount(t *testing.T) {
	for _, directories := range [][]string{nil, {"auth.json", "opencode.db"}} {
		root := jailedOpenCode(t)
		for _, name := range directories {
			mkdir(t, filepath.Join(root, name))
		}
		got := Defaults(filepath.Join(t.TempDir(), "home"), nil)
		if len(got.OpenCodeAccounts) != 0 {
			t.Fatalf("directories %v: OpenCodeAccounts = %#v, want none", directories, got.OpenCodeAccounts)
		}
	}
}

// An OpenCode data home that cannot be inspected costs only its account: the
// config still loads, the failure named as a discovery skip.
func TestLoadKeepsTheConfigWhenOpenCodeDiscoveryFails(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	blocker := writeFile(t, filepath.Join(root, "not-a-directory"), "")
	openCodeHome := filepath.Join(blocker, "opencode")
	t.Setenv(pfmengine.MustLookup(pfmengine.OpenCode).RootEnv, openCodeHome)
	path := writeFile(t, filepath.Join(root, "config.json"), `{"version":2,"theme":"tokyo-night"}`)
	got, err := Load(path, home, nil)
	if err != nil {
		t.Fatalf("Load(%s) error = %v, want the config kept", path, err)
	}
	inspect := filepath.Join(openCodeHome, "opencode.db")
	want := AccountSkip{
		ConfigDir: openCodeHome,
		Reason:    fmt.Sprintf("OpenCode discovery failed: inspect %s: stat %s: not a directory", inspect, inspect),
	}
	if got.Theme != "tokyo-night" || len(got.OpenCodeAccounts) != 0 || !slices.Contains(got.AccountSkips, want) {
		t.Fatalf("Load(%s) theme=%q opencode=%v skips=%#v, want tokyo-night, none and %#v",
			path, got.Theme, got.OpenCodeAccounts, got.AccountSkips, want)
	}
}
