package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOMPUIRoundTrip: install stages the template, commands and settings,
// a refused setting stopping none of the files; uninstall removes the files
// and leaves only the setting the user chose.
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

	runner.fail = "set"
	if err := e.wireOMPUI(t.Context()); err == nil || !strings.Contains(err.Error(), "config is locked") {
		t.Fatalf("a refused setting returned %v, want omp's own words", err)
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

	runner.fail = ""
	must(t, e.wireOMPUI(t.Context()))
	if got := runner.values["composer.shape"]; got != "professor-prompt" {
		t.Fatalf("installed composer.shape = %q, want professor-prompt", got)
	}

	e.options.Mode = ModeUninstall
	must(t, e.wireOMPUI(t.Context()))
	for _, path := range []string{command, closeout, template} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("uninstall left %s: %v", path, err)
		}
	}
	if len(runner.values) != 1 || runner.values["display.pinnedAgents"] != "full" {
		t.Errorf("uninstall left settings %v, want only the user's one", runner.values)
	}
}

// TestOMPAppendedPromptIsALinkToTheClone: install links the prompt, also over a
// copy of the same text and a link into a clone that moved, and uninstall takes
// the link away; the user's own text, file or link, stays through both.
func TestOMPAppendedPromptIsALinkToTheClone(t *testing.T) {
	t.Parallel()
	const text = "# Talking to the user\n"
	for _, tc := range []struct {
		name, file, link, want string // link is relative to the test's root
		ours                   bool
	}{
		{name: "nothing there", want: text, ours: true},
		{name: "a copy of the same text", file: text, want: text, ours: true},
		{name: "a link into a clone that moved", link: "gone/" + ompAppendPart, want: text, ours: true},
		{name: "the user's file", file: "my own words\n", want: "my own words\n"},
		{name: "the user's link", link: "own.md", want: "linked words\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, runner, _ := ompSettingsFixture(t, `{}`, "", "agent")
			root := e.options.Home
			e.options.SourceRepo = filepath.Join(root, "clone")
			source := filepath.Join(e.options.SourceRepo, filepath.FromSlash(ompAppendPart))
			writeFixture(t, source, text)
			writeFixture(t, filepath.Join(root, "own.md"), "linked words\n")
			path := filepath.Join(runner.home, ompAppendName)
			if tc.file != "" {
				writeFixture(t, path, tc.file)
			}
			if tc.link != "" {
				must(t, os.Symlink(filepath.Join(root, filepath.FromSlash(tc.link)), path))
			}

			must(t, e.wireOMPAppend(path))
			if got := readFixture(t, path); got != tc.want {
				t.Fatalf("installed prompt reads %q, want %q", got, tc.want)
			}
			if target, _ := os.Readlink(path); (target == source) != tc.ours {
				t.Fatalf("the prompt links to %q, pfm's own: want %v", target, tc.ours)
			}
			changed := e.report.Changed
			must(t, e.wireOMPAppend(path))
			if e.report.Changed != changed {
				t.Fatal("a second install changed the prompt again")
			}

			e.options.Mode = ModeUninstall
			must(t, e.wireOMPAppend(path))
			if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) != tc.ours {
				t.Fatalf("after uninstall the prompt is %v, removed: want %v", err, tc.ours)
			}
			if got := readFixture(t, source); got != text {
				t.Fatalf("uninstall changed the clone's file to %q", got)
			}
		})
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
