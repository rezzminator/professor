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

const (
	ompUltimateSkill    = "templates/global/skills/ultimate/SKILL.md"
	ompCommandOwnedMark = "# professor: generated from " + ompUltimateSkill
)

// wireOMPUltimate writes /ultimate, the ultimate skill's body word for word. It
// is a command, not a skill: omp describes every skill to the model in every
// chat, a command only when it is typed. A file the user wrote is kept.
func (installer *engine) wireOMPUltimate(home string) error {
	path := filepath.Join(home, "commands", "ultimate.md")
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp command %s: %w", path, err)
	}
	exists := err == nil
	if exists && !bytes.Contains(current, []byte(ompCommandOwnedMark)) {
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
		return fmt.Errorf("resolve the source of omp's /ultimate: %w", err)
	}
	skill, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(ompUltimateSkill)))
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip(fmt.Sprintf("omp /ultimate: no %s in %s", ompUltimateSkill, repo))
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the source of omp's /ultimate: %w", err)
	}
	want, err := ompUltimateCommand(skill)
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

// ompUltimateCommand is the skill as an omp command: its body unchanged under
// omp's frontmatter. omp adds what follows /ultimate after the body.
func ompUltimateCommand(skill []byte) ([]byte, error) {
	_, rest, opened := bytes.Cut(skill, []byte("---\n"))
	_, body, closed := bytes.Cut(rest, []byte("\n---\n"))
	if !opened || !closed || len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("%s has no frontmatter and body", ompUltimateSkill)
	}
	head := "---\n" + ompCommandOwnedMark + " by pfm install; edit it there\n" +
		"description: Take the named work, or the work in hand, past the model's own standard\n" +
		"argument-hint: \"[work]\"\n---\n"
	return append([]byte(head), body...), nil
}
