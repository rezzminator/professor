package themecmd

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/themesync"
)

// useOutcome is `pfm theme use` as --json prints it.
type useOutcome struct {
	Use    themesync.UseResult `json:"use"`
	Report *themesync.Report   `json:"report"`
}

// use is `pfm theme use {name}`: set the theme of every Claude account, then
// one sync when the sync is on. Exit 0 only when every account was written and
// the sync reports OK; every cause of exit 1 is named on stderr, which is what
// the VS Code extension shows.
func (run runner) use(args []string) int {
	cmd, code, ok := run.parse(verbUse, args)
	if !ok {
		return code
	}
	switch {
	case len(cmd.positional) == 0:
		fmt.Fprintf(run.stderr, "pfm theme use: needs exactly one theme name (use {name})\n%s\n", usage)
		return 2
	case len(cmd.positional) > 1:
		return run.unexpected(verbUse, cmd.positional[1])
	}
	env, err := run.deps.Env()
	if err != nil {
		return run.fail(err)
	}
	if cmd.herdrSession != nil {
		return run.useSession(env, cmd, *cmd.herdrSession)
	}
	result, useErr := run.deps.Ops.Use(env, cmd.positional[0])
	if result.Written == nil {
		result.Written = []string{}
	}
	if result.Refused == nil {
		result.Refused = []themesync.ThemeListError{}
	}
	code = 0
	for _, refusal := range result.Refused {
		fmt.Fprintf(run.stderr, "refused %s: %s\n", refusal.Path, pyvalue.OneLine(refusal.Error))
		code = 1
	}
	if !cmd.asJSON {
		for _, path := range result.Written {
			fmt.Fprintf(run.stdout, "wrote %s\n", path)
		}
	}
	if useErr != nil {
		if cmd.asJSON && result.Value != "" && !run.printJSON(useOutcome{Use: result}) {
			return 1
		}
		return run.fail(useErr)
	}
	var report *themesync.Report
	syncOn := run.deps.Ops.SyncOn(env.StateDir)
	if syncOn {
		synced, err := run.deps.Ops.Sync(run.ctx, env, false)
		if err != nil {
			fmt.Fprintf(run.stderr, "pfm theme: sync: %v\n", err)
			code = 1
		} else {
			report = &synced
			if !synced.OK() {
				fmt.Fprintf(run.stderr, "pfm theme: sync left surfaces out of sync: %s\n", badSurfaces(synced))
				code = 1
			}
		}
	}
	if cmd.asJSON {
		if !run.printJSON(useOutcome{Use: result, Report: report}) {
			return 1
		}
		return code
	}
	switch {
	case report != nil:
		drawMatrix(run.stdout, *report, run.deps.Color)
	case !syncOn:
		fmt.Fprintln(run.stdout, "theme sync is off: run pfm theme on to repaint tmux, herdr, VS Code and omp")
	}
	fmt.Fprintln(
		run.stdout,
		"open chats without a pinned theme follow live; for pinned chats, enable theme sync and run pfm chat reload in each one",
	)
	return code
}

// useSession is `pfm theme use {name} --herdr-session {session}`: one
// session's own theme, its converge report printed as use prints its sync.
func (run runner) useSession(env themesync.Env, cmd command, session string) int {
	result, report, err := run.deps.Ops.UseSession(run.ctx, env, cmd.positional[0], session)
	if err != nil {
		// A converge that failed after the pick was saved still says what it reached.
		if len(report.Surfaces) > 0 {
			if cmd.asJSON {
				run.printJSON(useOutcome{Use: result, Report: &report})
			} else {
				drawMatrix(run.stdout, report, run.deps.Color)
			}
		}
		return run.fail(err)
	}
	code := 0
	if !report.OK() {
		fmt.Fprintf(run.stderr, "pfm theme: sync left surfaces out of sync: %s\n", badSurfaces(report))
		code = 1
	}
	if cmd.asJSON {
		if !run.printJSON(useOutcome{Use: result, Report: &report}) {
			return 1
		}
		return code
	}
	drawMatrix(run.stdout, report, run.deps.Color)
	fmt.Fprintf(run.stdout, "Herdr session %s: %s; its chats take it at launch or resume (pfm chat reload)\n",
		session, result.Value)
	return code
}
