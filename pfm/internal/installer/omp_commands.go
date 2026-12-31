package installer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ompCommand is a typed command of omp: a skill of the source clone, or with asset a text written for omp.
type ompCommand struct{ name, description, hint, asset string }

// ompCommands are the commands the owner asked for in omp.
var ompCommands = []ompCommand{
	{"ultimate", "Take the named work, or the work in hand, past the model's own standard", "[work]", ""},
	{"closeout", "Finish what is open in this chat, report, then end it", "", "omp/closeout.md"},
	{
		"housekeeping",
		"Clear finished worktrees, branches and stashes, then land, pull or push what you say",
		"[repo, or what else to do]",
		"omp/housekeeping.md",
	},
	{
		"iterative-improvement",
		"Improve one thing round after round, measured, until the budget or the gains run out",
		"[what, and which way]",
		"omp/iterative-improvement.md",
	},
}

func (command ompCommand) skill() string {
	return "templates/global/skills/" + command.name + "/SKILL.md"
}

// ompFileMark opens the line that says pfm wrote a command or agent, whatever it was generated from.
const ompFileMark = "# professor: generated from "

func (command ompCommand) source() string {
	if command.asset != "" {
		return "pfm/internal/installer/assets/" + command.asset
	}
	return command.skill()
}

func (installer *engine) wireOMPCommands(home string) error {
	var failed error
	for _, command := range ompCommands {
		failed = errors.Join(failed, installer.wireOMPCommand(home, command))
	}
	return failed
}

// wireOMPCommand writes one command, its source's body word for word. It is a
// command, not a skill: omp describes every skill to the model in every chat, a
// command only when it is typed. A file the user wrote is kept.
func (installer *engine) wireOMPCommand(home string, command ompCommand) error {
	path := filepath.Join(home, "commands", command.name+".md")
	if installer.options.Mode == ModeUninstall {
		return installer.convergeOMPFile(path, ompFileMark, nil)
	}
	body, err := installer.ompCommandBody(command)
	if err != nil || body == nil {
		return err
	}
	return installer.convergeOMPFile(path, ompFileMark, command.render(body))
}

// ompCommandBody is the text of command: its asset, or its skill's body, nil where the clone has no such skill.
func (installer *engine) ompCommandBody(command ompCommand) ([]byte, error) {
	if command.asset != "" {
		return readAsset(command.asset)
	}
	repo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return nil, fmt.Errorf("resolve the source of omp's /%s: %w", command.name, err)
	}
	skill, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(command.skill())))
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip(fmt.Sprintf("omp /%s: no %s in %s", command.name, command.skill(), repo))
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the source of omp's /%s: %w", command.name, err)
	}
	_, rest, opened := bytes.Cut(skill, []byte("---\n"))
	_, body, closed := bytes.Cut(rest, []byte("\n---\n"))
	if !opened || !closed || len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("%s has no frontmatter and body", command.skill())
	}
	return body, nil
}

// render is body unchanged under omp's frontmatter. omp adds what follows the
// command's name after the body.
func (command ompCommand) render(body []byte) []byte {
	head := "---\n" + ompFileMark + command.source() + " by pfm install; edit it there\n" +
		"description: \"" + command.description + "\"\n"
	if command.hint != "" {
		head += "argument-hint: \"" + command.hint + "\"\n"
	}
	return append([]byte(head+"---\n"), body...)
}
