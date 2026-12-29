package hookentry

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	// gitGuardScriptName is the file name both kinds of worktree script carry.
	gitGuardScriptName = "worktree.sh"
	// gitGuardWorktreeSh is where a project's own worktree script lies, and
	// the tail of the machine-global one's link in a Claude config directory.
	gitGuardWorktreeSh = ".claude/scripts/" + gitGuardScriptName
)

// gitGuardScriptReaders only read the files their arguments name (git's
// writes are judged as git calls).
var gitGuardScriptReaders = strings.Fields(
	"cat ls head tail wc grep rg diff cmp stat file readlink realpath test [ echo printf cd git",
)

// gitGuardCaller is what every part of one command shares: who runs it, the
// home its `~` names and the parts beside it.
type gitGuardCaller struct {
	engine, mainChat bool
	command, home    string
	parts            []cmdparse.Part
}

// scriptWord is the word by which a part run in dir names a worktree script,
// as the program or a shell's argument; "" when it runs none. A word is one
// by its path, a worktree.sh in any scripts directory (a project's own, the
// machine-global source in any checkout, a look-alike), or by a link that
// leads to that source under any name. lost is set once dir is unknown.
func (caller *gitGuardCaller) scriptWord(part *cmdparse.Part, dir, lost string) string {
	words := []string{part.Program}
	if slices.Contains(gitGuardScriptRunners, filepath.Base(part.Program)) {
		words = part.Args
	}
	source := ""
	for _, word := range words {
		if strings.HasSuffix(word, gitGuardWorktreeSh) {
			return word
		}
		if caller.home == "" || (!strings.Contains(word, "/") && word == part.Program) || strings.HasPrefix(word, "-") {
			continue
		}
		if lost != "" && !filepath.IsAbs(word) {
			if filepath.Base(word) == gitGuardScriptName {
				return word
			}
			continue
		}
		abs := gitGuardJoin(dir, caller.expand(word))
		if strings.HasSuffix(abs, "/scripts/"+gitGuardScriptName) {
			return word
		}
		if source == "" {
			source = caller.globalSource()
		}
		if at, err := filepath.EvalSymlinks(abs); err == nil && at == source {
			return word
		}
	}
	return ""
}

// expand puts the home in place of a word's leading `~`.
func (caller *gitGuardCaller) expand(word string) string {
	if strings.HasPrefix(word, "~/") {
		return filepath.Join(caller.home, word[2:])
	}
	return word
}

// globalSource is the physical path of the machine-global worktree script in
// the clone pfm install recorded, or a word no path equals.
func (caller *gitGuardCaller) globalSource() string {
	if clone, err := paths.GlobalSourceRepo(caller.home); err == nil {
		if source, err := filepath.EvalSymlinks(
			filepath.Join(paths.GlobalScriptsDir(clone), gitGuardScriptName),
		); err == nil {
			return source
		}
	}
	return "no source"
}

// scriptRun reports whether the caller may run the worktree script word names
// from dir, and else a line saying why where the caller could mend it. A
// project's own script runs while git tracks it, and its helpers, unchanged
// from HEAD; the machine-global one under globalRun's conditions.
func (caller *gitGuardCaller) scriptRun(word, dir, lost string, part *cmdparse.Part, git deps.Runner) (bool, string) {
	if !caller.mainChat {
		return false, ""
	}
	path := caller.expand(word)
	if lost != "" && !filepath.IsAbs(path) {
		return false, fmt.Sprintf(gitGuardLost, lost)
	}
	abs := gitGuardJoin(dir, path)
	if !filepath.IsAbs(abs) {
		return false, ""
	}
	if strings.HasSuffix(abs, gitGuardWorktreeSh) && gitGuardScriptCommitted(abs, git) {
		return true, ""
	}
	return caller.globalRun(word, path, abs, dir, lost, part, git)
}

// globalRun judges a run of the machine-global script: word names it inside
// the Claude store's scripts directory (every account's config directory links
// to it), the link there leads to the recorded clone's source, that source is
// committed, nothing else in the command could change either, and the project
// it would run in has committed settings.
func (caller *gitGuardCaller) globalRun(
	word, path, abs, dir, lost string, part *cmdparse.Part, git deps.Runner,
) (bool, string) {
	store, err := filepath.EvalSymlinks(filepath.Join(claudelaunch.ClaudeStore(caller.home), "scripts"))
	if err != nil || filepath.Base(path) != gitGuardScriptName || strings.Contains(path+"/", "/../") {
		return false, ""
	}
	if at, err := filepath.EvalSymlinks(filepath.Dir(abs)); err != nil || at != store {
		return false, ""
	}
	source := caller.globalSource()
	if at, err := filepath.EvalSymlinks(abs); err != nil || at != source {
		return false, "git-guard: " + abs + " does not lead to the recorded Professor clone's script; pfm install links it."
	}
	if !gitGuardScriptCommitted(source, git) {
		return false, "git-guard: " + source + " is not committed unchanged in its clone."
	}
	// The shell leaves a quoted `~` alone, and follows a HOME the command set.
	set, changed := part.Env[guardHomeEnv]
	if (changed && set != caller.home) ||
		(path != word && strings.ContainsAny(caller.command, `"'\`) && caller.quotesTilde()) {
		return false, "git-guard cannot tell which home the command means: run the script by its absolute path."
	}
	if lost != "" {
		return false, fmt.Sprintf("git-guard cannot follow `%s` to the project the worktree script would run in:"+
			" use a literal absolute path there.", lost)
	}
	if beside := caller.beside(); beside != "" {
		return false, fmt.Sprintf("git-guard does not run the worktree script in one command with `%s`,"+
			" which could change it: run them apart.", beside)
	}
	why := gitGuardSettingsFault(dir, git)
	return why == "", why
}

// quotesTilde reports a `~` right after a quote or a backslash.
func (caller *gitGuardCaller) quotesTilde() bool {
	return slices.ContainsFunc([]string{`"~`, `'~`, `\~`}, func(quoted string) bool {
		return strings.Contains(caller.command, quoted)
	})
}

// beside is the first part of the command, as written, that names the script,
// a scripts directory or HOME and is neither a run of the script nor a reader.
// shortcut: a write through a directory above them or a variable the parse
// cannot know passes; judge writes by pcm-guard's reading if one ever does harm.
func (caller *gitGuardCaller) beside() string {
	touches := func(word string) bool {
		word = strings.TrimRight(word, "/")
		return strings.Contains(word, "/"+gitGuardScriptName) || word == gitGuardScriptName ||
			filepath.Base(word) == "scripts" || word == guardHomeEnv || strings.HasPrefix(word, guardHomeEnv+"=")
	}
	for i := range caller.parts {
		part := &caller.parts[i]
		wrote := slices.ContainsFunc(part.Redirs, func(r cmdparse.Redirect) bool {
			return strings.Contains(r.Op, ">") && touches(r.Target)
		})
		reads := slices.Contains(gitGuardScriptReaders, filepath.Base(part.Program)) ||
			caller.scriptWord(part, "/", "") != ""
		if wrote || (!reads && slices.ContainsFunc(part.Args, touches)) {
			return strings.TrimSpace(part.Program + " " + strings.Join(part.Args, " "))
		}
	}
	return ""
}

// gitGuardWorktreeHint is the worktree way for the repository dir lies in: its
// own script, the machine-global one, or gitter's setup.
func gitGuardWorktreeHint(dir, home string) string {
	isFile := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && !info.IsDir()
	}
	top := gitGuardTopLevel(dir)
	if own := filepath.Join(top, filepath.FromSlash(gitGuardWorktreeSh)); top != "" && isFile(own) {
		return "worktrees go through " + own + " — the main chat's alone, run while git tracks it (and its" +
			" worktree/ helpers) unchanged from HEAD; every other caller goes to gitter."
	}
	if global := filepath.Join(
		claudelaunch.ClaudeStore(home),
		"scripts",
		gitGuardScriptName,
	); top != "" && home != "" &&
		isFile(global) {
		return "worktrees go through " + global + " — the main chat's alone, run while git tracks it in the" +
			" Professor clone, and this project's " + gitGuardSettings + ", unchanged from HEAD; every other caller goes to gitter."
	}
	return gitGuardNoSetupHint
}

// gitGuardChdir is the directory a lasting `cd` run in dir moves to: home
// for a bare cd or `~`, a literal path joined onto dir. ok is false for one
// it cannot follow: a pushd or popd, a cd that is not Lasting (a subshell, a
// -c string, a condition), `cd -`, or a target the parse could not know.
// shortcut: CDPATH is not read, so a relative target CDPATH would redirect
// is judged against dir; read it if a relative cd ever reaches a script.
func gitGuardChdir(part *cmdparse.Part, dir, home string) (string, bool) {
	if filepath.Base(part.Program) != "cd" || !part.Lasting {
		return "", false
	}
	operands, _ := pcmGuardSplit(part.Args)
	target := home
	if len(operands) > 0 {
		target = operands[0]
	}
	if target == "-" || strings.ContainsAny(target, "$`") {
		return "", false
	}
	if target == "~" || strings.HasPrefix(target, "~/") {
		target = home + target[1:]
	}
	if !filepath.IsAbs(target) && !filepath.IsAbs(dir) {
		return "", false
	}
	return filepath.Clean(gitGuardJoin(dir, target)), true
}
