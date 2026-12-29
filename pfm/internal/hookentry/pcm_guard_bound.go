package hookentry

import (
	"context"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
)

// What bounds one call's reading. A program is judged once in each state it can run in, so a script
// that runs itself ends; a call whose programs differ without end stops at pcmGuardMaxCost.

const (
	// pcmGuardMaxShellDepth bounds shell programs read inside shell programs,
	// as cmdparse bounds nested -c strings; past it the command is unreadable.
	pcmGuardMaxShellDepth = 8
	// pcmGuardMaxCost bounds what one call's reading costs, in bytes read: each program, script and
	// patch its length, at least pcmGuardMinCost, every time it is read; a python name its program's
	// length pcmGuardNameCost times; a part or a written path in one directory pcmGuardPartCost; a word pcmGuardWordCost. The
	// texts the judge keeps are charged too, so it bounds memory. The largest script of this repo costs
	// a quarter of it.
	pcmGuardMaxCost  = 64 << 20
	pcmGuardMinCost  = 16 << 10
	pcmGuardPartCost = 1 << 10
	pcmGuardWordCost = 64
	pcmGuardNameCost = 4
	// engineGuardOverrun denies whatever the command names: a script past the bound went unread.
	engineGuardOverrun = "engine-guard stopped reading this command: the scripts it runs, and the ones they" +
		" run, are more than one call may hold. Run the inner scripts one by one."
)

// engineGuardDeadline is how long the engine guard judges before it denies unread. It sits inside
// codex's hook timeout (10 s), past which Codex runs the tool unjudged.
const engineGuardDeadline = 8 * time.Second

// judgeWithin is judge's deny reason, or engineGuardOverrun when ctx ends first. The abandoned judge
// ends with the hook's process.
func judgeWithin(ctx context.Context, judge func() string) string {
	done := make(chan string, 1)
	go func() { done <- judge() }()
	select {
	case reason := <-done:
		return reason
	case <-ctx.Done():
		return engineGuardOverrun
	}
}

// pcmGuardBudget is what one call's reading has cost, whether it passed the bound, the depth each program
// was judged at, the writes read in each interpreter program, and how often the call's heredoc files changed.
type pcmGuardBudget struct {
	cost     int
	overrun  bool
	heredocs int
	programs map[pcmGuardProgram]int
	writes   map[pcmGuardCodeText]pcmGuardFound
}

type pcmGuardCodeText struct{ lang, code string }

type pcmGuardFound struct {
	targets []string
	ok      bool
}

// pcmGuardProgram is a program and all its reading depends on but depth.
type pcmGuardProgram struct {
	lang, code, dir, path, args string
	trusted, inScript           bool
	heredocs                    int
}

// enters reports whether the program is still to be judged: not when it was in this state at this depth
// or a shallower one (its verdict is already in the judge, or the reading of it now under way adds it),
// nor past the bound.
func (judge *pcmGuardJudge) enters(lang, code, dir string, script cmdparse.Script, depth int) bool {
	program := pcmGuardProgram{
		lang:     lang,
		code:     code,
		dir:      dir,
		path:     script.Path,
		args:     strings.Join(script.Args, "\x00"),
		trusted:  judge.inTrusted,
		inScript: judge.scripts > 0 || lang == pcmGuardSh && script.Path != "",
		heredocs: judge.budget.heredocs,
	}
	if at, ok := judge.budget.programs[program]; ok && at <= depth {
		return false
	}
	if !judge.spend(len(code) + len(program.args)) {
		return false
	}
	if judge.budget.programs == nil {
		judge.budget.programs = map[pcmGuardProgram]int{}
	}
	judge.budget.programs[program] = depth
	return true
}

// spend charges the call for reading a text of size bytes; false is past the bound.
func (judge *pcmGuardJudge) spend(size int) bool {
	return judge.charge(max(size, pcmGuardMinCost))
}

// charge counts cost; false is past the bound, where the command counts as unreadable, and in engine mode
// is denied outright (engineGuardOverrun).
func (judge *pcmGuardJudge) charge(cost int) bool {
	budget := &judge.budget
	if budget.overrun || cost > pcmGuardMaxCost-budget.cost {
		budget.overrun, judge.unreadable = true, true
		return false
	}
	budget.cost += cost
	return true
}

// writes is pcmGuardWrites, each program read once and each target named once.
func (judge *pcmGuardJudge) writes(lang, code string) ([]string, bool) {
	text := pcmGuardCodeText{lang, code}
	found, known := judge.budget.writes[text]
	if !known {
		seen := map[string]bool{}
		targets, ok := pcmGuardWrites(lang, code, judge.charge)
		for _, target := range targets {
			if !seen[target] {
				seen[target] = true
				found.targets = append(found.targets, target)
			}
		}
		found.ok = ok
		if judge.budget.writes == nil {
			judge.budget.writes = map[pcmGuardCodeText]pcmGuardFound{}
		}
		judge.budget.writes[text] = found
	}
	return found.targets, found.ok
}

// shell judges shell code run in dir the way a Bash command is judged, one
// level deeper; past pcmGuardMaxShellDepth it is unreadable. script is the
// file the code came from, zero for inline code.
func (judge *pcmGuardJudge) shell(code, dir string, script cmdparse.Script, depth int) {
	if depth >= pcmGuardMaxShellDepth {
		judge.unread()
		return
	}
	if !judge.enters(pcmGuardSh, code, dir, script, depth) {
		return
	}
	if err := judge.bash(code, dir, script, depth+1); err != nil {
		judge.unread() // a malformed batch: the code went unread
	}
}

// unread marks the command unreadable, unless a trusted script's own part is what cannot be read.
func (judge *pcmGuardJudge) unread() {
	judge.unreadable = judge.unreadable || !judge.inTrusted
}
