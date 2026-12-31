package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOMPUIRoundTrip: install stages every extension and command and sets omp's
// settings, a refused setting stopping none of the files; uninstall removes the
// files and leaves only the setting the user chose.
func TestOMPUIRoundTrip(t *testing.T) {
	t.Parallel()
	e, runner, _ := ompSettingsFixture(t, `{"display.pinnedAgents":"full"}`, "", "agent")
	home, repo := runner.home, filepath.Join(e.options.Home, "clone")
	e.options.SourceRepo = repo
	body := "# Ultimate\n\nGo past it.\n"
	for _, command := range ompCommands {
		writeFixture(
			t,
			filepath.Join(repo, filepath.FromSlash(command.skill())),
			"---\nname: "+command.name+"\ndescription: d\n---\n"+body,
		)
	}
	extensions := []string{ // the embedded ones; TestOMPHandoffComesFromThePlugin holds what the loader loads
		"professor-ui.ts", "professor-effort.ts", "professor-artifacts.ts",
		"professor-cache.ts", "professor-crosschat.ts", "professor-mouse.ts",
		"professor-reload.ts", "professor-newchat.ts", "professor-agents.ts", "professor-commands.ts",
		"professor-rules.ts", "professor-web.ts", "professor-prompt.ts",
	}
	plugin := filepath.Join(repo, "plugins", "handoff-compaction", "plugins", "handoff-compaction")
	writeFixture(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), "{}")
	writeFixture(t, filepath.Join(plugin, "core", "items.ts"), "")
	writeFixture(t, filepath.Join(plugin, "omp", "index.ts"), "")

	runner.fail = "set"
	if err := e.wireOMPUI(t.Context()); err == nil || !strings.Contains(err.Error(), "config is locked") {
		t.Fatalf("a refused setting returned %v, want omp's own words", err)
	}
	for _, name := range extensions {
		want, err := readAsset("omp/" + name)
		if err != nil || readFixture(t, filepath.Join(home, "extensions", name)) != string(want) {
			t.Fatalf("staged %s differs from the asset (%v)", name, err)
		}
	}

	runner.fail = ""
	must(t, e.wireOMPUI(t.Context()))
	want, err := readAsset(ompUIAsset)
	must(t, err)
	shape, _ := runner.values["composer.shape"].(string)
	if !strings.Contains(string(want), `PROMPT_SHAPE = "`+shape+`"`) {
		t.Fatalf("the extension registers no prompt named %q", shape)
	}
	command, closeout := filepath.Join(home, "commands", "ultimate.md"), filepath.Join(home, "commands", "closeout.md")
	if got := readFixture(t, command); !strings.HasSuffix(got, "\n---\n"+body) ||
		strings.Contains(got, "name: ultimate") {
		t.Fatalf("command is not the skill's body under omp's frontmatter:\n%s", got)
	}
	own, err := readAsset("omp/closeout.md")
	must(t, err)
	if got := readFixture(t, closeout); !strings.HasSuffix(got, "\n---\n"+string(own)) ||
		strings.Contains(got, "argument-hint") {
		t.Fatalf("/closeout is not omp's own text under omp's frontmatter:\n%s", got)
	}

	template := filepath.Join(home, "SYSTEM_TEMPLATE.md")
	if !strings.Contains(readFixture(t, template), ompTemplateMark) {
		t.Fatal("the prompt template lacks the mark that tells it from the user's own")
	}

	handoff := filepath.Join(home, "extensions", ompHandoffLoader)
	readFixture(t, handoff)

	e.options.Mode = ModeUninstall
	must(t, e.wireOMPUI(t.Context()))
	gone := []string{command, closeout, handoff, template}
	for _, name := range extensions {
		gone = append(gone, filepath.Join(home, "extensions", name))
	}
	for _, path := range gone {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("uninstall left %s: %v", path, err)
		}
	}
	if len(runner.values) != 1 || runner.values["display.pinnedAgents"] != "full" {
		t.Errorf("uninstall left settings %v, want only the user's one", runner.values)
	}
}

// TestOMPTemplateOfTheUserStays: neither install nor uninstall touches a prompt template pfm did not write.
func TestOMPTemplateOfTheUserStays(t *testing.T) {
	t.Parallel()
	e, runner, _ := ompSettingsFixture(t, `{}`, "", "agent")
	path := filepath.Join(runner.home, "SYSTEM_TEMPLATE.md")
	writeFixture(t, path, "my own words\n")
	must(t, e.wireOMPTemplate(runner.home))
	e.options.Mode = ModeUninstall
	must(t, e.wireOMPTemplate(runner.home))
	if got := readFixture(t, path); got != "my own words\n" {
		t.Fatalf("the user's template became %q", got)
	}
}
