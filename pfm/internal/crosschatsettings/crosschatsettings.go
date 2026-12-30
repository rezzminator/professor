// Package crosschatsettings keeps pfm's part of crosschat's settings file true to pfm's accounts: crosschat, the
// server of the chat tools a model calls, starts a chat on the account it is asked for and through pfm's launcher.
//
//   - Of: pfm's part, from the machine's accounts.
//   - Part.Sync: the file holding it; Part.Plan, what Sync would write.
//   - Part.Without: the part an uninstall syncs.
//
// pfm's part is, by engine, the homes named by an account's number, the default among them, and pfm's launcher.
// Everything else in the file is its user's: homes of other names, a default naming one, a launcher of their own.
package crosschatsettings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The file's keys.
const (
	keyEngines = "engines"
	keyBin     = "bin"
	keyHomes   = "homes"
	keyDefault = "default"
)

// Part is what pfm writes into the settings file at Path.
type Part struct {
	Path    string
	engines map[string]engine // every engine pfm knows, by crosschat's name
}

type engine struct {
	bin, standard string // "" for none
	homes         map[string]string
}

// PartOf is pfm's part for machine, claudePrimary being the fleet's Claude account. An engine with no account has none.
func PartOf(env paths.Env, values paths.Values, machine pfmconfig.Config, claudePrimary int) Part {
	part := Part{Path: paths.CrosschatSettings(env, values.Home), engines: map[string]engine{}}
	for _, id := range pfmengine.All() {
		name := pfmengine.MustLookup(id).LongName
		set := engine{homes: map[string]string{}}
		switch id {
		case pfmengine.Claude:
			for _, account := range machine.Accounts {
				set.homes[strconv.Itoa(account.ID)] = account.ConfigDir
			}
		case pfmengine.Codex:
			for _, account := range machine.CodexAccounts {
				set.homes[strconv.Itoa(account.ID)] = account.Home
			}
		case pfmengine.OMP:
			for _, account := range machine.OMPAccounts {
				set.homes[strconv.Itoa(account.ID)] = account.Home
			}
		}
		if machine.AccountChoices(id) > 0 {
			set.bin = values.EngineLauncher(name)
		}
		if primary := strconv.Itoa(machine.PrimaryAccountFor(id, claudePrimary)); set.homes[primary] != "" {
			set.standard = primary
		}
		part.engines[name] = set
	}
	return part
}

// Launchers are the engines, by crosschat's name, that pfm's launcher starts, each with its program.
func (part Part) Launchers() map[string]string {
	launchers := map[string]string{}
	for name, set := range part.engines {
		if set.bin != "" {
			launchers[name] = set.bin
		}
	}
	return launchers
}

// Homes counts the accounts part names.
func (part Part) Homes() int {
	count := 0
	for _, set := range part.engines {
		count += len(set.homes)
	}
	return count
}

// Without is part with none of pfm's own: what its removal leaves.
func (part Part) Without() Part {
	bare := Part{Path: part.Path, engines: map[string]engine{}}
	for name := range part.engines {
		bare.engines[name] = engine{}
	}
	return bare
}

// Sync writes part into the file and reports whether that changed it. A file that is not JSON is its user's to
// repair: it stays as it is, and the error names it.
func (part Part) Sync() (bool, error) {
	current, wanted, err := part.Plan()
	if err != nil || bytes.Equal(current, wanted) {
		return false, err
	}
	if wanted == nil {
		info, err := os.Lstat(part.Path)
		if err != nil {
			return false, fmt.Errorf("inspect crosschat's settings: %w", err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if err := os.Remove(part.Path); err != nil {
				return false, fmt.Errorf("remove crosschat's settings: %w", err)
			}
			return true, nil
		}
		wanted = []byte("{}\n") // a linked file is its user's: it is emptied, never unlinked
	}
	target := part.Path
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved // a linked file stays a link
	}
	if err := atomicfile.Write(target, wanted, 0o600); err != nil {
		return false, fmt.Errorf("write crosschat's settings: %w", err)
	}
	return true, nil
}

// Plan is the file as it is and as part has it, nil for no file.
func (part Part) Plan() (current, wanted []byte, err error) {
	current, err = os.ReadFile(part.Path)
	if errors.Is(err, fs.ErrNotExist) {
		current, err = nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read crosschat's settings: %w", err)
	}
	document := map[string]any{}
	if len(bytes.TrimSpace(current)) != 0 {
		if document, err = decodeSettings(current); err != nil {
			return nil, nil, fmt.Errorf("crosschat's settings %s are not JSON pfm can add to: %w", part.Path, err)
		}
	}
	before, err := json.Marshal(document)
	if err != nil {
		return nil, nil, fmt.Errorf("encode crosschat's settings: %w", err)
	}
	engines, err := objectAt(document, keyEngines)
	if err != nil {
		return nil, nil, fmt.Errorf("crosschat's settings %s: %w", part.Path, err)
	}
	for _, name := range slices.Sorted(maps.Keys(part.engines)) {
		if err := part.engines[name].into(engines, name); err != nil {
			return nil, nil, fmt.Errorf("crosschat's settings %s: %s.%w", part.Path, keyEngines, err)
		}
	}
	put(document, keyEngines, engines)
	after, err := json.Marshal(document)
	if err != nil {
		return nil, nil, fmt.Errorf("encode crosschat's settings: %w", err)
	}
	switch {
	case bytes.Equal(before, after): // its user's own spacing stays
		return current, current, nil
	case len(document) == 0:
		return current, nil, nil
	}
	var text bytes.Buffer
	if err := json.Indent(&text, after, "", "  "); err != nil {
		return nil, nil, fmt.Errorf("encode crosschat's settings: %w", err)
	}
	return current, append(text.Bytes(), '\n'), nil
}

// decodeSettings reads the file keeping every number as its user wrote it; a `null` document is an empty one.
func decodeSettings(content []byte) (map[string]any, error) {
	var document map[string]any
	if !json.Valid(content) { // the decoder alone would take a value followed by anything
		return nil, json.Unmarshal(content, &document)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	if document == nil {
		document = map[string]any{}
	}
	return document, nil
}

// into puts set into the engine called name of engines, beside what its user wrote there.
func (set engine) into(engines map[string]any, name string) error {
	entry, err := objectAt(engines, name)
	if err != nil {
		return err
	}
	homes, err := objectAt(entry, keyHomes)
	if err != nil {
		return fmt.Errorf("%s.%w", name, err)
	}
	maps.DeleteFunc(homes, func(home string, _ any) bool { return accountName(home) })
	for home, path := range set.homes {
		homes[home] = path
	}
	put(entry, keyHomes, homes)
	if bin, _ := entry[keyBin].(string); bin == "" || paths.IsEngineLauncher(bin) {
		putText(entry, keyBin, set.bin)
	}
	if standard, _ := entry[keyDefault].(string); standard == "" || accountName(standard) || homes[standard] == nil {
		putText(entry, keyDefault, set.standard)
	}
	put(engines, name, entry)
	return nil
}

// accountName reports whether a home's name is one pfm gives: an account's number.
func accountName(name string) bool {
	return name != "" && strings.Trim(name, "0123456789") == ""
}

// objectAt is the object at key of parent, a new one where there is none.
func objectAt(parent map[string]any, key string) (map[string]any, error) {
	switch value := parent[key].(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return value, nil
	}
	return nil, fmt.Errorf("%s is not an object", key)
}

// put sets the object at key of parent, or drops an empty one.
func put(parent map[string]any, key string, value map[string]any) {
	if len(value) == 0 {
		delete(parent, key)
		return
	}
	parent[key] = value
}

// putText sets the text at key of parent, or drops an empty one.
func putText(parent map[string]any, key, value string) {
	if value == "" {
		delete(parent, key)
		return
	}
	parent[key] = value
}
