package installer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	ompUIAsset          = "omp/professor-ui.ts"
	ompSettingTimeout   = 20 * time.Second
	ompUltimateSkill    = "templates/global/skills/ultimate/SKILL.md"
	ompCommandOwnedMark = "# professor: generated from " + ompUltimateSkill
)

// ompUISettings are omp's own settings that would draw what professor-ui.ts
// draws a second time: its status segments (the working marker and the mode
// stay, which only omp knows) and its list of running sub-agents.
var ompUISettings = []struct{ key, value string }{
	{"statusLine.preset", "custom"},
	{"statusLine.leftSegments", `["pi","mode"]`},
	{"statusLine.rightSegments", "[]"},
	{"statusLine.contextLine", "off"},
	{"display.pinnedAgents", "off"},
}

// wireOMPUI puts Professor's status lines and /ultimate into every omp home in
// use, or takes them back on uninstall. Neither reaches the model on its own:
// the extension only draws, and a command's text is sent when the user types it.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	var failed error
	for _, home := range installer.options.OMPHomes {
		failed = errors.Join(failed, installer.wireOMPStatusLines(ctx, home), installer.wireOMPUltimate(home))
	}
	return failed
}

// wireOMPStatusLines stages the extension. omp's settings are changed only in
// the run that first creates it, and only where the user set nothing, so a
// setting turned back later stays as the user left it.
func (installer *engine) wireOMPStatusLines(ctx context.Context, home string) error {
	path := filepath.Join(home, "extensions", filepath.Base(ompUIAsset))
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp extension %s: %w", path, err)
	}
	exists := err == nil
	if installer.options.Mode == ModeUninstall {
		if !exists {
			return nil
		}
		return errors.Join(
			installer.change("remove "+path, func() error { return os.Remove(path) }),
			installer.resetOMPUISettings(ctx, home),
		)
	}
	want, err := readAsset(ompUIAsset)
	if err != nil {
		return fmt.Errorf("read embedded asset %s: %w", ompUIAsset, err)
	}
	if exists && bytes.Equal(current, want) {
		installer.ok(path)
		return nil
	}
	if !exists {
		// Before the file: a failure here leaves it absent, so the next run tries again.
		if err := installer.setOMPUISettings(ctx, home); err != nil {
			return err
		}
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}

func (installer *engine) setOMPUISettings(ctx context.Context, home string) error {
	set, err := installer.ompSettings(ctx, home)
	if err != nil {
		return err
	}
	for _, setting := range ompUISettings {
		if _, chosen := set[setting.key]; chosen {
			installer.skip(fmt.Sprintf("omp %s in %s: keeping your own value", setting.key, home))
			continue
		}
		if err := installer.change(
			fmt.Sprintf("set omp %s = %s in %s", setting.key, setting.value, home),
			func() error {
				_, err := installer.omp(ctx, home, "config", "set", setting.key, setting.value)
				return err
			},
		); err != nil {
			return err
		}
	}
	return nil
}

// resetOMPUISettings returns each setting that still holds install's value to
// omp's default.
func (installer *engine) resetOMPUISettings(ctx context.Context, home string) error {
	set, err := installer.ompSettings(ctx, home)
	if err != nil {
		return err
	}
	for _, setting := range ompUISettings {
		if !sameOMPValue(set[setting.key], setting.value) {
			continue
		}
		if err := installer.change(fmt.Sprintf("reset omp %s in %s", setting.key, home), func() error {
			_, err := installer.omp(ctx, home, "config", "reset", setting.key)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// sameOMPValue compares a value omp printed as JSON with one of ompUISettings,
// a bare word or a JSON list.
func sameOMPValue(printed json.RawMessage, value string) bool {
	var word string
	if json.Unmarshal(printed, &word) == nil {
		return word == value
	}
	var compact bytes.Buffer
	return json.Compact(&compact, printed) == nil && compact.String() == value
}

// ompSettings is every setting the home's own config.yml sets, by key.
func (installer *engine) ompSettings(ctx context.Context, home string) (map[string]json.RawMessage, error) {
	out, err := installer.omp(ctx, home, "config", "list", "--scope=global", "--json")
	if err != nil {
		return nil, err
	}
	var listed map[string]struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("read omp's settings in %s: %w", home, err)
	}
	values := make(map[string]json.RawMessage, len(listed))
	for key, setting := range listed {
		values[key] = setting.Value
	}
	return values, nil
}

// omp runs omp on one home. omp writes its own config.yml, under its own lock,
// so a chat changing a setting at the same moment loses nothing.
func (installer *engine) omp(ctx context.Context, home string, args ...string) ([]byte, error) {
	engine := pfmengine.MustLookup(pfmengine.OMP)
	binary := cmp.Or(installer.options.OMPBinary, engine.Binary)
	ctx, cancel := context.WithTimeout(ctx, ompSettingTimeout)
	defer cancel()
	argv := append([]string{binary}, args...)
	result, err := installer.processRunner().Run(ctx, argv, deps.RunOptions{
		// A profile this shell runs under would answer for its own home instead.
		Env: append(os.Environ(), engine.HomeEnv+"="+home, "OMP_PROFILE="), Dir: home,
	})
	if err != nil {
		return nil, fmt.Errorf("%v in %s: %w: %s", argv, home, err, bytes.TrimSpace(result.Stderr))
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("%v in %s: exit %d: %s", argv, home, result.ExitCode, bytes.TrimSpace(result.Stderr))
	}
	return result.Stdout, nil
}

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
