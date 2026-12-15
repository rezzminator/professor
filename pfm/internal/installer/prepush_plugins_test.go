package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestWirePluginPrePushGates(t *testing.T) {
	ownedDrifted := PluginPrePushMarker + "\nexit 0\n"
	for _, tc := range []struct {
		name         string
		fromCheckout bool
		hookBefore   string // "" = no hook
		pluginHooks  string // core.hooksPath set in the plugin repository
		globalHooks  string // core.hooksPath set only in the owner's global git config
		brokenGit    bool   // the plugin's .git points nowhere
		wantHook     func(clone string) string
		wantOut      func(clone, hook string) string
	}{
		{
			name: "absent hook is installed", fromCheckout: true,
			wantHook: func(clone string) string { return string(PluginPrePushHook(clone)) },
			wantOut: func(_, hook string) string {
				return "  change  install pre-push leak gate in plugin demo (" + hook + ")\n"
			},
		},
		{
			name: "a global core.hooksPath makes git ignore the hook", fromCheckout: true, globalHooks: "/global-hooks",
			wantHook: func(string) string { return "" },
			wantOut: func(_, _ string) string {
				return "  skip    pre-push gate not wired in plugin demo — left alone: core.hooksPath=/global-hooks\n"
			},
		},
		{
			name: "an unresolvable plugin directory warns and never fails the run", fromCheckout: true, brokenGit: true,
			wantHook: func(string) string { return "" },
			wantOut: func(_, _ string) string {
				return "  warn    pre-push gate in plugin demo unresolved: git rev-parse --show-toplevel: exit 128\n"
			},
		},
		{
			name: "drifted owned hook is rewritten", fromCheckout: true, hookBefore: ownedDrifted,
			wantHook: func(clone string) string { return string(PluginPrePushHook(clone)) },
			wantOut: func(_, hook string) string {
				return "  change  install pre-push leak gate in plugin demo (" + hook + ")\n"
			},
		},
		{
			name: "current owned hook is already armed", fromCheckout: true,
			hookBefore: "CURRENT",
			wantHook:   func(clone string) string { return string(PluginPrePushHook(clone)) },
			wantOut: func(_, hook string) string {
				return "  ok      pre-push gate armed in plugin demo (" + hook + ")\n"
			},
		},
		{
			name: "foreign hook is left alone", fromCheckout: true, hookBefore: "#!/bin/sh\nexit 3\n",
			wantHook: func(string) string { return "#!/bin/sh\nexit 3\n" },
			wantOut: func(_, _ string) string {
				return "  skip    pre-push gate not wired in plugin demo — left alone: a pre-push hook pfm does not own\n"
			},
		},
		{
			name: "plugin core.hooksPath is left alone", fromCheckout: true, pluginHooks: "custom-hooks",
			wantHook: func(string) string { return "" },
			wantOut: func(_, _ string) string {
				return "  skip    pre-push gate not wired in plugin demo — left alone: core.hooksPath=custom-hooks\n"
			},
		},
		{
			name:     "release host wires nothing and says nothing",
			wantHook: func(string) string { return "" },
			wantOut:  func(_, _ string) string { return "" },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			global := filepath.Join(t.TempDir(), "gitconfig")
			content := ""
			if tc.globalHooks != "" {
				content = "[core]\n\thooksPath = " + tc.globalHooks + "\n"
			}
			if err := os.WriteFile(global, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			clone := t.TempDir()
			plugin := filepath.Join(clone, "plugins", "demo")
			if tc.brokenGit {
				if err := os.WriteFile(
					filepath.Join(mkdirAll(t, plugin), ".git"),
					[]byte("gitdir: /nonexistent\n"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			} else {
				prepushGit.Must(t, mkdirAll(t, plugin), "init", "-q")
			}
			inTree := filepath.Join(clone, "plugins", "professor") // in-tree: no repository of its own
			if err := os.MkdirAll(inTree, 0o755); err != nil {
				t.Fatal(err)
			}
			hook := filepath.Join(plugin, ".git", "hooks", "pre-push")
			if tc.hookBefore != "" {
				content := tc.hookBefore
				if content == "CURRENT" {
					content = string(PluginPrePushHook(clone))
				}
				if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := testjail.WriteExecutableNeverRun(hook, []byte(content), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pluginHooks != "" {
				prepushGit.Must(t, plugin, "config", "core.hooksPath", tc.pluginHooks)
			}
			var stdout bytes.Buffer
			installer := &engine{
				options: Options{
					Home: t.TempDir(), SourceRepo: clone, Stdout: &stdout, ProcessRunner: prepushGit,
					ClaudePluginsFromCheckout: tc.fromCheckout,
				},
				apply: true,
			}
			if err := installer.wirePluginPrePushGates(context.Background()); err != nil {
				t.Fatalf("wirePluginPrePushGates() error = %v", err)
			}
			if want := tc.wantOut(clone, hook); stdout.String() != want {
				t.Fatalf("stdout = %q, want %q", stdout.String(), want)
			}
			got, _ := os.ReadFile(hook)
			if string(got) != tc.wantHook(clone) {
				t.Fatalf("hook %s = %q, want %q", hook, got, tc.wantHook(clone))
			}
			if want := tc.wantHook(clone); want != "" {
				if info, err := os.Stat(hook); err != nil || info.Mode().Perm()&0o111 == 0 {
					t.Fatalf("hook %s is not executable: %v", hook, err)
				}
			}
			if _, err := os.Stat(filepath.Join(clone, "plugins", "professor", ".git", "hooks")); err == nil {
				t.Fatal("the in-tree professor plugin got a hooks directory")
			}
		})
	}
}

// mkdirAll creates dir and returns it.
func mkdirAll(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPluginPrePushHookQuotesTheClone(t *testing.T) {
	got := string(PluginPrePushHook("/a b/it's"))
	want := "#!/usr/bin/env bash\n" + PluginPrePushMarker + "\n" +
		`PFM_LEAK_CHECK_ROOT='/a b/it'\''s' exec '/a b/it'\''s'/.githooks/pre-push "$@"` + "\n"
	if got != want {
		t.Fatalf("hook = %q, want %q", got, want)
	}
}

func TestInstallLeavesAnotherCloneHooksPathAlone(t *testing.T) {
	clone := buildSourceCloneWithPrePushHook(t)
	prepushGit.Must(t, clone, "config", "core.hooksPath", "elsewhere")
	var stdout bytes.Buffer
	installer := &engine{
		options: Options{Home: t.TempDir(), SourceRepo: clone, Stdout: &stdout, ProcessRunner: prepushGit},
		apply:   true,
	}
	if err := installer.armSourceRepoPrePushGate(clone); err != nil {
		t.Fatal(err)
	}
	want := "  skip    pre-push gate not armed in " + clone + " — core.hooksPath=elsewhere is set; left alone (want .githooks)\n"
	if stdout.String() != want || gitConfigValue(t, clone, "core.hooksPath") != "elsewhere" {
		t.Fatalf(
			"stdout = %q (want %q), core.hooksPath = %q",
			stdout.String(),
			want,
			gitConfigValue(t, clone, "core.hooksPath"),
		)
	}
}
