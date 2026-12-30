package installer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

// ompCommand is one skill of the source clone that omp gets as a typed command.
type ompCommand struct{ name, description, hint string }

// ompCommands are the skills the owner asked for in omp.
var ompCommands = []ompCommand{
	{"ultimate", "Take the named work, or the work in hand, past the model's own standard", "[work]"},
	{"closeout", "Finish this chat completely: sweep what is open, do or ask, report", ""},
}

func (command ompCommand) skill() string {
	return "templates/global/skills/" + command.name + "/SKILL.md"
}

func (command ompCommand) ownedMark() string {
	return "# professor: generated from " + command.skill()
}

func (installer *engine) wireOMPCommands(home string) error {
	var failed error
	for _, command := range ompCommands {
		failed = errors.Join(failed, installer.wireOMPCommand(home, command))
	}
	return failed
}

// wireOMPCommand writes one command, its skill's body word for word. It is a
// command, not a skill: omp describes every skill to the model in every chat, a
// command only when it is typed. A file the user wrote is kept.
func (installer *engine) wireOMPCommand(home string, command ompCommand) error {
	path := filepath.Join(home, "commands", command.name+".md")
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp command %s: %w", path, err)
	}
	exists := err == nil
	if exists && !bytes.Contains(current, []byte(command.ownedMark())) {
		installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", path), nil)
		return nil
	}
	if installer.options.Mode == ModeUninstall {
		if !exists {
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	repo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve the source of omp's /%s: %w", command.name, err)
	}
	skill, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(command.skill())))
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip(fmt.Sprintf("omp /%s: no %s in %s", command.name, command.skill(), repo))
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the source of omp's /%s: %w", command.name, err)
	}
	want, err := command.render(skill)
	if err != nil {
		return err
	}
	if exists && bytes.Equal(current, want) {
		installer.ok(path)
		return nil
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}

// render is the skill as an omp command: its body unchanged under omp's
// frontmatter. omp adds what follows the command's name after the body.
func (command ompCommand) render(skill []byte) ([]byte, error) {
	_, rest, opened := bytes.Cut(skill, []byte("---\n"))
	_, body, closed := bytes.Cut(rest, []byte("\n---\n"))
	if !opened || !closed || len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("%s has no frontmatter and body", command.skill())
	}
	head := "---\n" + command.ownedMark() + " by pfm install; edit it there\n" +
		"description: \"" + command.description + "\"\n"
	if command.hint != "" {
		head += "argument-hint: \"" + command.hint + "\"\n"
	}
	return append([]byte(head+"---\n"), body...), nil
}
