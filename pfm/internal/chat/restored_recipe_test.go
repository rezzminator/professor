package chat

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestRestoredRecipeCarriesItsFoldersPersona(t *testing.T) {
	for _, kind := range []compose.Kind{compose.ResumeClaude, compose.ResumeCodex, compose.ResumeOpenCode} {
		t.Run(kind.String(), func(t *testing.T) {
			fleet := testjail.Fleet(t)
			bin := t.TempDir()
			for _, name := range []string{"claude", "codex", "opencode"} {
				script := []byte("#!/bin/sh\nexit 0\n")
				if err := testjail.WriteExecutableNeverRun(filepath.Join(bin, name), script, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			credentials := []byte(`{"tokens":{"access_token":"jailed","account_id":"jailed-account"}}`)
			if err := atomicfile.Write(filepath.Join(fleet, "codex", "auth.json"), credentials, 0o600); err != nil {
				t.Fatal(err)
			}
			runtime, err := config.LoadRuntime("")
			if err != nil {
				t.Fatal(err)
			}
			runtime.Config.Claude.Binary = filepath.Join(bin, "claude")
			root := t.TempDir()
			desk := filepath.Join(root, "docs", "desk")
			manifest := `{"prompt":"desk.md","engines":["claude","codex","opencode"],"effort":"high"}`
			for path, body := range map[string]string{
				paths.WorkbenchManifest(desk):                      manifest,
				filepath.Join(desk, ".professor", "desk.md"):       "You are desk.",
				filepath.Join(desk, "CLAUDE.md"):                   "Desk.\n",
				filepath.Join(root, ".professor", "baseline.json"): "{}",
				config.PathIn(root):                                `{"envs":{"TEAM_MODE":"strict"}}`,
			} {
				if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			row := compose.Row{Kind: kind, CWD: desk, Name: "restored"}
			account := runtime.Config.PrimaryAccountFor(compose.EngineForKind(kind), 1)
			recipe, err := restoredRecipe(row, "c8b40132-3190-4b56-9368-d2f78930a340", account, runtime, io.Discard)
			if err != nil || recipe == nil || !slices.Contains(recipe.Env, "TEAM_MODE=strict") {
				t.Fatalf(
					"restoredRecipe(%s) = %+v, %v; want TEAM_MODE=strict from %s",
					kind,
					recipe,
					err,
					config.PathIn(root),
				)
			}
			carried := slices.Concat(recipe.Args, recipe.Env)
			for _, word := range map[compose.Kind][]string{
				compose.ResumeClaude: {filepath.Join(desk, ".professor", "desk.md"), "high"},
				compose.ResumeCodex: {
					`model_reasoning_effort="high"`, "developer_instructions=\"\"\"\nYou are desk.\"\"\"",
				},
				compose.ResumeOpenCode: {
					"PFM_OPENCODE_SYSTEM_FILE=" + filepath.Join(desk, ".professor", "desk.md"), "PFM_OPENCODE_VARIANT=high",
				},
			}[kind] {
				if !slices.Contains(carried, word) {
					t.Fatalf("restoredRecipe(%s) = %q, lacks the workbench's %q", kind, carried, word)
				}
			}
			runtime.ConfigError = errors.New("parse fixture.config.json: unexpected EOF")
			recipe, err = restoredRecipe(row, "c8b40132-3190-4b56-9368-d2f78930a340", account, runtime, io.Discard)
			want := `chat "restored": its launch cannot be rendered from the current config: ` + runtime.ConfigError.Error()
			if recipe != nil || err == nil || err.Error() != want {
				t.Fatalf(
					"restoredRecipe(%s) on a broken config = %+v, %v; want the refusal %q",
					kind,
					recipe,
					err,
					want,
				)
			}
			if kind != compose.ResumeClaude { // the other engines take any account number
				return
			}
			runtime.ConfigError = nil
			recipe, err = restoredRecipe(row, "c8b40132-3190-4b56-9368-d2f78930a340", 99, runtime, io.Discard)
			prefix := `chat "restored": its launch cannot be rendered from the current config: `
			if recipe != nil || err == nil || !strings.HasPrefix(err.Error(), prefix) {
				t.Fatalf(
					"restoredRecipe(%s) on an unrostered account = %+v, %v; want a refusal opening %q",
					kind,
					recipe,
					err,
					prefix,
				)
			}
		})
	}
}
