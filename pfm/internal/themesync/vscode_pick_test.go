package themesync

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVSCodePickNamesOnlyTheGenerationItsThemeMade walks the extension's
// vscode-pick.json (native.js picked) through Sync: the contract names the
// picking window's scope only at the generation the picked theme made; a
// typed `pfm theme use` (even of the theme a window picked), a settings write,
// a stale pick and an unreadable pick name none; every
// window's ack of a picked generation reads in sync.
func TestVSCodePickNamesOnlyTheGenerationItsThemeMade(t *testing.T) {
	h := newHarness(t)
	h.on()
	pickPath := filepath.Join(h.stateDir, "vscode-pick.json")
	pickB := func(value string) string { return `{"value":"` + value + `","scope":"workspace:B"}` }
	const pickA = `{"value":"light","scope":"workspace:A"}`
	for _, step := range []struct {
		name, pick, theme string
		use               bool // the theme arrives by UseTheme, `pfm theme use`, not a settings write
		wantGeneration    int
		wantPick          string
		wantPending       bool
		wantSourceDetail  string
	}{
		{"a pick of a new theme names its window", pickB("light"), "light", false, 2, "workspace:B", false, ""},
		{"another window re-picking the theme in force makes a new generation", pickA, "light", false, 3, "workspace:A", false, ""},
		{"the same window re-picking makes none", pickA, "light", false, 3, "workspace:A", false, ""},
		{"a pick its pfm theme use has not written yet waits", pickB("dark"), "light", false, 3, "workspace:A", true, ""},
		{"the waiting pick's theme lands", "", "dark", false, 4, "workspace:B", false, ""},
		{"a typed use of the theme a window picked makes every window follow", "", "dark", true, 5, "", false, ""},
		{"a typed use of the theme every window follows makes none", "", "dark", true, 5, "", false, ""},
		{"the extension's own use keeps its window's pick", pickB("light"), "light", true, 6, "workspace:B", false, ""},
		{"a settings write of another theme names no window", "", "dark", false, 7, "", false, ""},
		{"a stale pick is dropped by the next generation", pickB("custom:gone"), "light", false, 8, "", false, ""},
		{
			"an unreadable pick names no window and says so", `{`, "dark", false, 9, "", false,
			" · vscode-pick.json unreadable, every VS Code window follows: unexpected end of JSON input",
		},
	} {
		if step.pick != "" {
			if err := os.WriteFile(pickPath, []byte(step.pick), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if step.use {
			if _, err := UseTheme(h.env, step.theme, editJSON); err != nil {
				t.Fatalf("%s: UseTheme(%q): %v", step.name, step.theme, err)
			}
		} else {
			h.write(settingsRel, `{"theme":"`+step.theme+`"}`)
		}
		report := h.sync(false)
		var contract struct {
			Generation int    `json:"generation"`
			Pick       string `json:"pick"`
		}
		contractPath := filepath.Join(h.stateDir, "current.json")
		raw, err := os.ReadFile(contractPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &contract); err != nil {
			t.Fatalf("%s: parse %s: %v", step.name, contractPath, err)
		}
		if report.Generation != step.wantGeneration || contract.Generation != step.wantGeneration ||
			contract.Pick != step.wantPick {
			t.Errorf("%s: sync gen %d, %s gen %d pick %q; want gen %d pick %q",
				step.name, report.Generation, contractPath, contract.Generation, contract.Pick,
				step.wantGeneration, step.wantPick)
		}
		_, statErr := os.Stat(pickPath)
		pending := statErr == nil
		if pending != step.wantPending || (statErr != nil && !errors.Is(statErr, os.ErrNotExist)) {
			t.Errorf("%s: %s pending = %v (%v), want %v", step.name, pickPath, pending, statErr, step.wantPending)
		}
		source := row(t, report, surfaceClaude)
		if !strings.HasSuffix(source.Detail, step.wantSourceDetail) {
			t.Errorf("%s: claude row %q, want it to end %q", step.name, source.Detail, step.wantSourceDetail)
		}
		h.ackVscode(step.wantGeneration)
		wantVerdict(t, h.status(), surfaceVscode, VerdictInSync, "")
	}
}

// editJSON is UseTheme's settings edit for this package's tests, which cannot
// import installer.EditSettings (installer imports themesync).
func editJSON(path string, apply func(document map[string]any) error) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	document := map[string]any{}
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	if err := apply(document); err != nil {
		return err
	}
	content, err := json.Marshal(document)
	if err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o600)
}
