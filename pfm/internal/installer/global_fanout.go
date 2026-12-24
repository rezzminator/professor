package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ReportGlobalAgents prints the machine rows `engine-sync doctor --machine`
// classifies — the Claude store's agents registry and every Codex agents
// registry against the recorded clone — as "doctor: {message}" lines, and
// counts its warn and fail rows. The clone is resolved here, the same way the
// installer anchors its links: no marker and no clone at the default path is
// the no-clone state engine-sync names; a clone that cannot be resolved is an
// UNRESOLVED warning. An engine-sync that could not run is a failing row,
// never an absent one. codexHomes resolves through ResolveCodexHomes, as
// install's do, so doctor checks the Codex homes the config's roster names;
// an install run with --skip-engine codex wrote none of them, and doctor
// still checks the roster's. runner runs engine-sync; nil is the real one.
func ReportGlobalAgents(
	w io.Writer,
	home string,
	claudeAbsent bool,
	env paths.Env,
	capabilities []string,
	accountDirs []string,
	codexHomes []string,
	runner deps.Runner,
) (warnings, failures int) {
	options := enginesync.MachineDoctorOptions{
		ClaudeConfigDir: ClaudeStore(home),
		CodexHomes:      ResolveCodexHomes(home, codexHomes),
		ClaudeAbsent:    claudeAbsent,
	}
	resolved := true
	if !claudeAbsent {
		repo, cloned, err := RecordedGlobalClone(home)
		if err != nil {
			fmt.Fprintf(
				w,
				"doctor: global-agents source=%s state=UNRESOLVED error=%s hint=\"run pfm install\"\n",
				home,
				err,
			)
			// The version rows need no clone; the registry rows would read the
			// unset SourceRepo as NO-CLONE, so only they are left out.
			warnings, resolved = 1, false
		} else if cloned {
			options.SourceRepo = repo
		}
	}
	engineSync := enginesync.Runner{Env: env, Home: home, Exec: runner, Capabilities: capabilities}
	if err := engineSync.RequireMinimumVersion(context.Background()); err != nil {
		fmt.Fprintf(w, "doctor: global-agents state=FAIL %v\n", err)
		return warnings, 1
	}
	versionWarnings, versionFailures := ReportEngineSyncVersions(w, home, env, accountDirs, runner)
	warnings += versionWarnings
	failures += versionFailures
	if !resolved {
		return warnings, failures
	}
	rows, err := engineSync.MachineDoctor(context.Background(), options)
	if err != nil {
		fmt.Fprintf(w, "doctor: global-agents state=FAIL %v\n", err)
		return warnings, failures + 1
	}
	for _, row := range rows {
		fmt.Fprintf(w, "doctor: %s\n", row.Message)
		switch row.Level {
		case enginesync.LevelWarn:
			warnings++
		case enginesync.LevelFail:
			failures++
		}
	}
	return warnings, failures
}

// RecordedGlobalClone resolves the clone a prior install anchored on, and
// whether there is one at all: no marker and nothing at the default path is
// no clone. A marker or path that cannot be inspected is an error, never "no
// clone".
func RecordedGlobalClone(home string) (string, bool, error) {
	repo, err := paths.GlobalSourceRepo(home)
	if err != nil {
		return "", false, err
	}
	if _, markerErr := os.Lstat(paths.SourceRepoPath(home)); errors.Is(markerErr, fs.ErrNotExist) {
		if _, repoErr := os.Lstat(repo); errors.Is(repoErr, fs.ErrNotExist) {
			return repo, false, nil
		} else if repoErr != nil {
			return "", false, fmt.Errorf("inspect source repository %s: %w", repo, repoErr)
		}
	} else if markerErr != nil {
		return "", false, fmt.Errorf("inspect source repository marker: %w", markerErr)
	}
	return repo, true, nil
}

// wireGlobalSkills fetches source skills, then links template skills into both registries.
func (installer *engine) wireGlobalSkills() error {
	sourceRepo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve global skills source repository: %w", err)
	}
	// Source-fetched skills first: their retirement frees a name that newly
	// clashes with a template skill before wireTemplateSkills links it. Their
	// failure costs them alone: every template skill still links.
	fetchedErr := installer.wireSourceFetchedSkills(sourceRepo)
	return errors.Join(fetchedErr, installer.wireTemplateSkills(sourceRepo))
}

// wireTemplateSkills links clone skill directories into both skills registries.
// sources.json is a registry, not a skill; an absent or empty source is reported.
func (installer *engine) wireTemplateSkills(sourceRepo string) error {
	source := filepath.Join(sourceRepo, "templates", "global", "skills")
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip("global skills source absent at " + source + " (0 entries)")
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect global skills source %s: %w", source, err)
	}
	linked := 0
	var failed error // one skill's failure costs only that skill
	for _, entry := range entries {
		path := filepath.Join(source, entry.Name())
		info, statErr := os.Stat(path)
		if statErr != nil {
			installer.skip("SKILL-SOURCE-UNREADABLE " + entry.Name() + " (" + statErr.Error() + ")")
			continue
		}
		if !info.IsDir() {
			continue
		}
		linked++
		failed = errors.Join(failed, installer.wireGlobalSkill(sourceRepo, path, entry.Name()))
	}
	if linked == 0 {
		installer.skip("global skills source empty at " + source + " (0 skill directories)")
	}
	return failed
}

// wireGlobalSkill links one clone skill directory into the store and ~/.agents/skills.
func (installer *engine) wireGlobalSkill(sourceRepo, source, name string) error {
	if _, err := os.Stat(filepath.Join(source, "SKILL.md")); errors.Is(err, fs.ErrNotExist) {
		installer.skip("SKILL-SOURCE-MISSING " + name + " (" + filepath.Join(source, "SKILL.md") + " absent)")
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect %s skill source: %w", name, err)
	}
	var failed error
	for _, target := range installer.skillSourceLinkTargets(name) {
		failed = errors.Join(failed, installer.wireGlobalLink(source, target, sourceRepo, true))
	}
	return failed
}
