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
	"reflect"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	ompConfig         = "config" // omp's settings command
	ompUIAsset        = "omp/professor-ui.ts"
	ompPromptShape    = "professor-prompt" // the id professor-ui.ts registers
	ompSettingTimeout = 20 * time.Second
)

// ompUISettings are omp's own settings that professor-ui.ts rests on: its prompt
// between two rules in one colour, omp's status segments that would draw the
// same facts twice off (the mode stays, which only omp knows), and the screen
// omp keeps itself. On the default inline screen omp resends the whole chat to
// the terminal each time an opened agent is left: 8.5 MB in a day-old chat.
// was is the value installs before the prompt set, "" where they set none.
var ompUISettings = []struct {
	key, value, was string
	withPrompt      bool
}{
	{key: "composer.shape", value: ompPromptShape, withPrompt: true},
	{key: "tui.screen", value: "fullscreen", withPrompt: true},
	{key: "statusLine.sessionAccent", value: "false", withPrompt: true},
	{key: "statusLine.preset", value: "custom"},
	{key: "statusLine.leftSegments", value: `["mode"]`, was: `["pi","mode"]`, withPrompt: true},
	{key: "statusLine.rightSegments", value: "[]"},
	{key: "statusLine.contextLine", value: "off"},
	{key: "display.pinnedAgents", value: "off"},
}

// ompAgentCache keeps sub-agents on the 5-minute prompt cache, as Claude's are:
// they rarely outlive it, and an hour's entry costs more to write. omp takes no
// wildcard, so every agent it ships is named; an entry outranks the lifetime
// the chat itself was started with.
var ompAgentCache = struct{ key, value string }{
	"task.agentCacheRetentionOverrides",
	`{"init":"short","reviewer":"short","scout":"short","security-reviewer":"short","sonic":"short","task":"short"}`,
}

// wireOMPUI puts Professor's status lines, /ultimate and the sub-agents' cache
// lifetime into every omp home in use, or takes them back on uninstall. None
// reaches the model on its own: the extension only draws and opens an agent the
// user picked, and a command's text is sent when the user types it.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	var failed error
	for _, home := range installer.ompHomesPresent() {
		failed = errors.Join(
			failed, installer.wireOMPStatusLines(ctx, home), installer.wireOMPAgentCache(ctx, home),
			installer.wireOMPUltimate(home),
		)
	}
	return failed
}

// wireOMPAgentCache sets ompAgentCache where the user set no value of their own,
// an empty map included; uninstall resets it while it still holds install's.
func (installer *engine) wireOMPAgentCache(ctx context.Context, home string) error {
	set, err := installer.ompSettings(ctx, home)
	if err != nil {
		return err
	}
	current, chosen := set[ompAgentCache.key]
	ours := chosen && sameOMPValue(current, ompAgentCache.value)
	verb, args := "set", []string{ompConfig, "set", ompAgentCache.key, ompAgentCache.value}
	if installer.options.Mode == ModeUninstall {
		if !ours {
			return nil
		}
		verb, args = "reset", []string{ompConfig, "reset", ompAgentCache.key}
	} else if chosen {
		if ours {
			installer.ok(fmt.Sprintf("omp %s in %s", ompAgentCache.key, home))
		} else {
			installer.skip(fmt.Sprintf("omp %s in %s: keeping your own value", ompAgentCache.key, home))
		}
		return nil
	}
	return installer.change(fmt.Sprintf("%s omp %s in %s", verb, ompAgentCache.key, home), func() error {
		_, err := installer.omp(ctx, home, args...)
		return err
	})
}

// wireOMPStatusLines stages the extension. omp's settings are changed only in
// the run that first creates it, those that came with the prompt in the one that
// updates an extension from before it, and only where the user set nothing, so a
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
	// Before the file: a failure here leaves it as it was, so the next run tries again.
	if !exists || !bytes.Contains(current, []byte(ompPromptShape)) {
		if err := installer.setOMPUISettings(ctx, home, exists); err != nil {
			return err
		}
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}

// setOMPUISettings sets ompUISettings, in an update only those that came with the prompt.
func (installer *engine) setOMPUISettings(ctx context.Context, home string, update bool) error {
	set, err := installer.ompSettings(ctx, home)
	if err != nil {
		return err
	}
	for _, setting := range ompUISettings {
		current, chosen := set[setting.key]
		if update && !setting.withPrompt || chosen && sameOMPValue(current, setting.value) {
			continue
		}
		if chosen && (setting.was == "" || !sameOMPValue(current, setting.was)) {
			installer.skip(fmt.Sprintf("omp %s in %s: keeping your own value", setting.key, home))
			continue
		}
		if err := installer.change(
			fmt.Sprintf("set omp %s = %s in %s", setting.key, setting.value, home),
			func() error {
				_, err := installer.omp(ctx, home, ompConfig, "set", setting.key, setting.value)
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
			_, err := installer.omp(ctx, home, ompConfig, "reset", setting.key)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// sameOMPValue compares a value omp printed as JSON with one install sets: a
// bare word, a JSON list, or a map whatever the order of its keys.
func sameOMPValue(printed json.RawMessage, value string) bool {
	var held, want any
	if json.Unmarshal(printed, &held) != nil {
		return false
	}
	if json.Unmarshal([]byte(value), &want) != nil {
		want = value
	}
	return reflect.DeepEqual(held, want)
}

// ompSettings is every setting the home's own config.yml sets, by key.
func (installer *engine) ompSettings(ctx context.Context, home string) (map[string]json.RawMessage, error) {
	out, err := installer.omp(ctx, home, ompConfig, "list", "--scope=global", "--json")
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
