package hookentry

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// programFile is the file lang's interpreter runs for the operand word in
// dir: of a folder, python runs its __main__.py; any other operand is itself.
func (judge *pcmGuardJudge) programFile(lang, word, dir string) string {
	if abs, ok := judge.resolve(word, dir); ok && lang == pcmGuardPython {
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return filepath.Join(abs, "__main__.py")
		}
	}
	return word
}

// engineGuardIsScript reports a regular file that opens with #!.
func engineGuardIsScript(abs string) bool {
	if info, err := os.Stat(abs); err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := os.Open(abs)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	head := make([]byte, 2)
	n, _ := io.ReadFull(file, head)
	return n == 2 && string(head) == "#!"
}

// engineMentions reports a framework file named in the command or in a file it read, a trusted script's
// text aside.
func (judge *pcmGuardJudge) engineMentions(command string) bool {
	if pcmGuardMentions(command, engineGuardMentionNames) {
		return true
	}
	for abs, text := range judge.texts {
		if !judge.trusted[abs] && pcmGuardMentions(text, engineGuardMentionNames) {
			return true
		}
	}
	return false
}

// run judges code the script file holds, as program judges inline code; the
// shell code reads `$0` and its arguments from script.
//
// A script file the engine could not have changed is trusted: one it may not write (a framework file or a
// plugin copy pfm install made) or one git tracks with HEAD's content (the engine cannot commit). Its own
// unreadable and blind parts do not count and its text is no mention, so the repo's test entries run; what
// it plainly writes still lands in pcmOnly (runTrusted), and an untrusted script it runs is judged in full.
func (judge *pcmGuardJudge) run(lang, code, dir string, script cmdparse.Script, depth int) {
	outer := judge.inTrusted
	defer func() { judge.inTrusted = outer }()
	if judge.inTrusted = judge.trusts(script.Path); judge.inTrusted {
		judge.runTrusted(lang, code, dir, script, depth)
		return
	}
	judge.runCode(lang, code, dir, script, depth)
}

// output judges a word the call writes: a later part running that file finds it untrusted.
func (judge *pcmGuardJudge) output(word, dir string) {
	judge.word(word, dir)
	if abs, ok := judge.resolve(word, dir); ok && judge.scope.engine {
		if judge.trusted == nil {
			judge.trusted = map[string]bool{}
		}
		judge.trusted[abs] = false
	}
}

// trusts reports a script file neither the engine nor an earlier part of this call could have changed.
func (judge *pcmGuardJudge) trusts(abs string) bool {
	if abs == "" || !judge.scope.engine {
		return false
	}
	if trusted, ok := judge.trusted[abs]; ok {
		return trusted
	}
	if judge.trusted == nil {
		judge.trusted = map[string]bool{}
	}
	protected, _ := judge.scope.class(abs)
	judge.trusted[abs] = protected || engineGuardCommitted(abs, judge.git)
	return judge.trusted[abs]
}

// engineGuardCommitted reports a file git tracks whose content on disk is
// HEAD's. Any failure (no repo, untracked, git missing) is untrusted.
func engineGuardCommitted(abs string, git deps.Runner) bool {
	ctx, cancel := context.WithTimeout(context.Background(), clock.Bound(engineGuardGitTimeout))
	defer cancel()
	run := obs.Runner(git)
	dir, base := filepath.Dir(abs), filepath.Base(abs)
	head, err := run.Run(
		ctx,
		[]string{gitProgram, "-C", dir, "rev-parse", "--verify", "-q", "HEAD:./" + base},
		deps.RunOptions{},
	)
	if err != nil || head.ExitCode != 0 {
		return false
	}
	disk, err := run.Run(ctx, []string{gitProgram, "-C", dir, "hash-object", "--", base}, deps.RunOptions{})
	if err != nil || disk.ExitCode != 0 {
		return false
	}
	sum := strings.TrimSpace(string(head.Stdout))
	return sum != "" && sum == strings.TrimSpace(string(disk.Stdout))
}
