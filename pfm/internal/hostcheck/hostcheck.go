// Package hostcheck owns every host detector: each recognises one old or wrong shape on the host and returns a row with its fix line. pfm install runs them before any write and refuses on a BLOCK row; pfm doctor prints the same rows.
//
// adopted_projects.go: adopted-projects, the always-on rule listing this host's adopted projects, out of date.
// function_hooks.go: function-hook plugins gated off by Claude Code's cached rollout flag.
// owned.go: pfm-owned settings and third-party MCP servers in an account's files.
// plan.go: the upgrade order every fix runs in.
// retired_paths.go: the retired-path registry, host paths the current pfm no longer uses.
// retired_store_entry.go: links and store copies a retired store entry leaves behind.
// runtime_entries.go: the top-level entries runtime evidence claims.
// shell_env.go: Claude Code variables pfm's shell exports that an account's settings env lacks.
// store.go: an account directory resolving to the store.
// stray_dir.go: Claude state files a launch with the wrong config dir wrote.
// tmux_servers.go: abandoned empty pfm tmux servers.
package hostcheck

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

type Severity string

const (
	Block    Severity = "BLOCK"
	Warn     Severity = "WARN"
	Accepted Severity = "ACCEPTED"
	// Skipped is a check that did not look, because where pfm runs it cannot see
	// its subject: the row names what was not checked and how to check it, and
	// counts as neither a warning nor a block.
	Skipped Severity = "SKIPPED"
)

const (
	checkThirdPartyMCP = "third-party-mcp"
	classUnclassified  = "unclassified"
)

type Row struct {
	Severity Severity
	Check    string
	Path     string
	Problem  string
	Fix      string
}

// Line renders "{severity} {check} {path} — {problem}".
func (row Row) Line() string {
	return fmt.Sprintf("%s %s %s — %s", row.Severity, row.Check, row.Path, row.Problem)
}

// Render is the one printed form of a row, shared by pfm doctor and the
// install refusal: "{prefix}{Line}\n{prefix}  fix: {Fix}\n". The refusal
// carries the fix because a rolled-back binary's doctor may have no host checks.
func (row Row) Render(prefix string) string {
	if row.Severity == Accepted {
		return prefix + row.Line() + "\n"
	}
	return prefix + row.Line() + "\n" + prefix + "  fix: " + row.Fix + "\n"
}

type Env struct {
	Home, Store, ConfigPath, StateDB, CacheDB string
	Accounts                                  []config.Account
	AcceptedMCP                               []config.AcceptedMCP
	Now                                       time.Time
	// Environ is pfm's own process environment, KEY=VALUE: the login shell's
	// exports when pfm runs from a terminal, a chat's when it runs in one.
	Environ []string
	// TmuxDir is pfm's tmux socket directory, the one the chat probe reads.
	TmuxDir string
	// Tmux probes the servers under TmuxDir; nil is the real tmux.
	Tmux TmuxServerClient
	// ProcRoot is the proc root an account's live chats are read from; empty is the host's.
	ProcRoot string
	// Retired is the clone's retired lists; RetiredErr says they could not be
	// read, and every check needing them then reports it.
	Retired    retired.Lists
	RetiredErr error
	// AdoptedProjects is what the adopted-projects rule is computed from.
	AdoptedProjects installer.AdoptedProjectsInput
}

// EnvFor builds the read-only detector environment from the loaded runtime.
func EnvFor(runtime config.Runtime, now time.Time) Env {
	home := runtime.Paths.Home
	lists, listsErr := retired.LoadLists(home)
	return Env{
		Home: home, Store: installer.ClaudeStore(home), ConfigPath: runtime.Config.Path,
		StateDB: runtime.Paths.StateDB, CacheDB: runtime.Paths.CacheDB,
		Accounts: runtime.Config.Accounts, Now: now,
		Environ: os.Environ(), TmuxDir: runtime.Paths.TmuxDir, ProcRoot: runtime.Paths.ProcRoot,
		AcceptedMCP: runtime.Config.Doctor.AcceptedMCP,
		Retired:     lists, RetiredErr: listsErr,
		AdoptedProjects: installer.ReadAdoptedProjectsInput(context.Background(), runtime.Config),
	}
}

// retiredUnread is the row of a check that needs the retired lists and could
// not read or parse them; ok is false when they were read. An absent file is
// no row: the install skips every retirement step naming it and doctor's
// retired_lists row fails on it, so the gate never refuses what install skips.
func retiredUnread(env Env, check string) (row Row, ok bool) {
	if env.RetiredErr == nil || errors.Is(env.RetiredErr, fs.ErrNotExist) {
		return Row{}, false
	}
	file, err := retired.ListsPath(env.Home)
	if err != nil {
		// The clone itself did not resolve: RetiredErr names why.
		file = retired.FileRel
	}
	return unreadable(check, file, env.RetiredErr), true
}

type Detector struct {
	Check  string
	Detect func(Env) ([]Row, error)
}

func Detectors() []Detector {
	return []Detector{
		{"pfm-settings", pfmSettings},
		{"stray-dir", strayDir},
		{"account-is-store", accountIsStore},
		{"store-identity", storeIdentity},
		{"home-state-file", homeStateFile},
		{"account-entry-real", accountEntryReal},
		{checkRetiredStoreEntry, retiredStoreEntry},
		{classUnclassified, unclassified},
		{checkThirdPartyMCP, thirdPartyMCP},
		{"stale-state-tmp", staleStateTmp},
		{"beside-backup", besideBackup},
		{checkFunctionHookModules, functionHookModules},
		{checkShellClaudeEnv, shellClaudeEnv},
		{checkTmuxServers, tmuxServers},
		{checkAdoptedProjects, adoptedProjectsRule},
	}
}

func RunAll(env Env) []Row { return runDetectors(env, Detectors()) }

func runDetectors(env Env, detectors []Detector) []Row {
	var rows []Row
	for _, detector := range detectors {
		found, err := detector.Detect(env)
		rows = append(rows, found...)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			rows = append(rows, unreadable(detector.Check, detector.Check, err))
		}
	}
	return rows
}

func Count(rows []Row, severity Severity) int {
	count := 0
	for _, row := range rows {
		if row.Severity == severity {
			count++
		}
	}
	return count
}

func unreadable(check, path string, err error) Row {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		path, err = pathErr.Path, pathErr.Err
	}
	return Row{
		Block,
		check,
		path,
		fmt.Sprintf("UNREADABLE %s: %v", path, err),
		"make " + path + " readable to you, then rerun",
	}
}

func inspectPath(rows *[]Row, check, path string) fs.FileInfo {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		*rows = append(*rows, unreadable(check, path, err))
		return nil
	}
	return info
}

func readFile(rows *[]Row, check, path string) ([]byte, bool) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		*rows = append(*rows, unreadable(check, path, err))
		return nil, false
	}
	return raw, true
}

func readDir(rows *[]Row, check, path string) []fs.DirEntry {
	entries, err := os.ReadDir(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		*rows = append(*rows, unreadable(check, path, err))
	}
	return entries
}

func sortedAccounts(env Env) []config.Account {
	accounts := append([]config.Account(nil), env.Accounts...)
	sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].ID < accounts[j].ID })
	return accounts
}

func firstAccountDir(env Env) string {
	accounts := sortedAccounts(env)
	if len(accounts) == 0 {
		return config.DefaultAccountDir(env.Home, 1)
	}
	return accounts[0].ConfigDir
}

func claudeDirs(env Env) []string {
	dirs := []string{env.Store}
	for _, account := range sortedAccounts(env) {
		dirs = append(dirs, account.ConfigDir)
	}
	return uniquePaths(dirs)
}

func uniquePaths(candidates []string) []string {
	var result []string
	seen := map[string]bool{}
	for _, path := range candidates {
		physical := paths.PhysicalPath(path)
		if !seen[physical] {
			seen[physical] = true
			result = append(result, path)
		}
	}
	return result
}

// removeKeeping is the one door for a printed fix that deletes each of removes
// while keeping keep: it returns fix only when no remove is the same file as
// keep after following links, since deleting one name of a single file
// deletes the data the fix promises to keep. One file under two names returns
// a fix that deletes neither. A failed sameness stat appends check's
// UNREADABLE row, whose fix deletes nothing, and returns false.
func removeKeeping(rows *[]Row, check, keep, fix string, removes ...string) (string, bool) {
	for _, remove := range removes {
		same, err := samePhysicalFile(keep, remove)
		if err != nil {
			*rows = append(*rows, unreadable(check, remove, err))
			return "", false
		}
		if same {
			return remove + " and " + keep + " are one file through a link: delete neither; " +
				"replace the link with a real copy, then rerun pfm doctor", true
		}
	}
	return fix, true
}

// samePhysicalFile reports whether a and b are one file after following links. A path
// with nothing at it is no file; a dangling link is a stat error.
func samePhysicalFile(a, b string) (bool, error) {
	aInfo, err := statPresent(a)
	if err != nil || aInfo == nil {
		return false, err
	}
	bInfo, err := statPresent(b)
	if err != nil || bInfo == nil {
		return false, err
	}
	return os.SameFile(aInfo, bInfo), nil
}

func statPresent(path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lstatErr := os.Lstat(path); errors.Is(lstatErr, fs.ErrNotExist) {
			return nil, nil
		}
	}
	return info, err
}
