package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// vscodeClaudeConfigDir is the account VS Code's Claude runs on: the best
// account when the caller decided it, else the primary.
func (installer *engine) vscodeClaudeConfigDir() string {
	if installer.options.VSCodeClaudeConfigDir != "" {
		return installer.options.VSCodeClaudeConfigDir
	}
	return installer.options.PrimaryConfigDir
}

// SyncVSCodeClaudeConfigDir points every VS Code settings file whose
// CLAUDE_CONFIG_DIR pfm owns at the directory want decides, rewriting only a
// file whose value differs, through install's own merge: a value the operator
// edited after install is relinquished and left alone, as install leaves it.
// want runs only when some file is owned, so a host without VS Code wiring pays
// one ledger read. The settings and ledger writes run as one commit span on
// ctx's gate, so a prompt hook's deadline never leaves a settings file moved
// with its ledger record behind, which the next sync would read as an operator
// edit. It returns the settings files it rewrote.
func SyncVSCodeClaudeConfigDir(ctx context.Context, home string, want func() (string, error)) ([]string, error) {
	managedRoot := managedRootForHome(home)
	ownershipPath := filepath.Join(managedRoot, vscodeOwnershipName)
	ownership, extensions, indexRegistrations, ownershipRaw, err := readVSCodeOwnership(ownershipPath)
	if err != nil {
		return nil, fmt.Errorf("read VS Code ownership %s: %w", ownershipPath, err)
	}
	owned := make([]string, 0, len(ownership))
	for path, record := range ownership {
		if record.EnvOwned {
			owned = append(owned, path)
		}
	}
	if len(owned) == 0 {
		return nil, nil
	}
	sort.Strings(owned)
	dir, err := want()
	if err != nil {
		return nil, fmt.Errorf("decide VS Code's Claude account: %w", err)
	}
	if dir == "" {
		return nil, nil
	}
	end, open := deps.BeginCommit(ctx)
	if !open {
		return nil, nil
	}
	defer end()
	installer := &engine{
		options: Options{Home: home, Stdout: io.Discard, VSCodeClaudeConfigDir: dir},
		apply:   true, stamp: clock.Real.Now().Format("20060102-150405"), managedRoot: managedRoot,
	}
	var rewritten []string
	var failures []error
	for _, path := range owned {
		updated, next, changed, err := installer.vscodeClaudeEnvironmentUpdate(path, ownership[path])
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if changed {
			if err := installer.writeVSCodeSettings(path, updated); err != nil {
				failures = append(failures, fmt.Errorf("write VS Code settings %s: %w", path, err))
				continue
			}
			rewritten = append(rewritten, path)
		}
		ownership[path] = next
	}
	failures = append(failures,
		installer.writeVSCodeOwnership(ownershipPath, ownershipRaw, ownership, extensions, indexRegistrations))
	return rewritten, errors.Join(failures...)
}

// vscodeClaudeEnvironmentUpdate is one settings file's CLAUDE_CONFIG_DIR merge;
// a file gone since install has nothing to point.
func (installer *engine) vscodeClaudeEnvironmentUpdate(
	path string,
	record vscodeOwnershipRecord,
) ([]byte, vscodeOwnershipRecord, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, record, false, nil
	}
	if err != nil {
		return nil, record, false, fmt.Errorf("read VS Code settings %s: %w", path, err)
	}
	document, err := decodeJSONCObject(raw)
	if err != nil {
		return nil, record, false, fmt.Errorf("decode VS Code settings %s: %w", path, err)
	}
	entries, next, changed, err := installer.mergeVSCodeClaudeEnvironment(document, record)
	if err != nil || !changed {
		if err != nil {
			err = fmt.Errorf("VS Code settings %s: %w", path, err)
		}
		return nil, next, false, err
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return nil, record, false, fmt.Errorf("encode VS Code Claude environment: %w", err)
	}
	updated, err := setJSONCProperty(raw, 0, vscodeEnvironmentKey, encoded)
	if err != nil {
		return nil, record, false, fmt.Errorf("set VS Code Claude environment in %s: %w", path, err)
	}
	return updated, next, true, nil
}
