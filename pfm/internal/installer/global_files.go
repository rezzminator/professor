package installer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/globallink"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// globalFiles is a store registry whose entries are single files of one
// extension linked one by one from templates/global/{registry}.
type globalFiles struct{ registry, ext, noun string }

// globalFileRegistries are the rules Claude loads and the scripts a main chat
// runs by their path in the Claude home.
var globalFileRegistries = []globalFiles{
	{registry: globalRulesRegistry, ext: ".md", noun: "rule"},
	{registry: globalScriptsRegistry, ext: ".sh", noun: "script"},
}

// source is the clone directory whose files become the registry's links.
func (files globalFiles) source(clone string) string {
	return filepath.Join(paths.GlobalTemplatesDir(clone), files.registry)
}

// names lists the regular files of the registry's extension in a clone's
// source and names every other entry in skipped. An absent source wraps
// fs.ErrNotExist; install, the registry plan and doctor all enumerate through
// it so they never disagree on what ships.
func (files globalFiles) names(source string) (names, skipped []string, err error) {
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect global %s source %s: %w", files.registry, source, err)
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && filepath.Ext(entry.Name()) == files.ext {
			names = append(names, entry.Name())
		} else {
			skipped = append(skipped, filepath.Join(source, entry.Name()))
		}
	}
	return names, skipped, nil
}

// wireGlobalFiles links each clone file into its store registry, as
// wireGlobalCommands does for commands. Dead links are pruned separately by
// retireDeadRegistryLinks.
func (installer *engine) wireGlobalFiles(files globalFiles) error {
	sourceRepo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve global %s source repository: %w", files.registry, err)
	}
	source := files.source(sourceRepo)
	names, skipped, err := files.names(source)
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip("global " + files.registry + " source absent at " + source + " (0 entries)")
		return nil
	}
	if err != nil {
		return err
	}
	for _, path := range skipped {
		installer.skip(
			"global " + files.registry + " source entry " + path + " is not a regular " + files.ext + " file; not linked",
		)
	}
	if len(names) == 0 {
		installer.skip(
			"global " + files.registry + " source holds no " + files.ext + " " + files.noun + " at " + source + " (0 entries)",
		)
		return nil
	}
	target := filepath.Join(installer.options.ConfigDir, files.registry)
	var failed error // one file's failure costs only that file's link
	for _, name := range names {
		failed = errors.Join(failed, installer.wireGlobalLink(
			filepath.Join(source, name), filepath.Join(target, name), sourceRepo, false,
		))
	}
	return failed
}

// report prints one "doctor: {registry}" row per file whose store link is not
// correct, with the fix, then one summary row. A clone or source that cannot
// be read is a failing row, never "0 rules": a file never linked is a warning
// (install owns the fix), a conflict a warning install preserves.
func (files globalFiles) report(w io.Writer, home string) (warnings, failures int) {
	rows := doctorRows{w: w}
	row := "doctor: " + files.registry
	clone, cloned, err := RecordedGlobalClone(home)
	if err != nil {
		rows.fail(files.registry, "state=CHECK-FAILED error=%s", err)
		return rows.warnings, rows.failures
	}
	if !cloned {
		fmt.Fprintf(w, "%s state=NO-CLONE source=%s\n", row, clone)
		return rows.warnings, rows.failures
	}
	source := files.source(clone)
	names, _, err := files.names(source)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(w, "%s state=NO-SOURCE source=%s (0 %s)\n", row, source, files.registry)
		return rows.warnings, rows.failures
	}
	if err != nil {
		rows.fail(files.registry, "state=CHECK-FAILED error=%s", err)
		return rows.warnings, rows.failures
	}
	linked := 0
	for _, name := range names {
		target := filepath.Join(ClaudeStore(home), files.registry, name)
		state, found, err := globallink.ClassifyLink(target, filepath.Join(source, name), clone, globallink.File)
		if err != nil {
			rows.fail(files.registry, "state=CHECK-FAILED error=%s", err)
			continue
		}
		if state == globallink.Correct {
			linked++
			continue
		}
		// install preserves a conflict, so rerunning it alone never clears the row.
		fix := installFix
		if state == globallink.Conflict {
			fix = "pfm install preserves it; move it aside, then run pfm install --yes"
		}
		rows.warn(files.registry, "%s state=%s — %s; %s",
			target, state, globallink.DescribeState(state, target, filepath.Join(source, name), found), fix)
	}
	if rows.warnings == 0 && rows.failures == 0 {
		fmt.Fprintf(w, "%s ok (%d linked)\n", row, linked)
	}
	return rows.warnings, rows.failures
}
