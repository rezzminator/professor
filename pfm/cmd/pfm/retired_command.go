package main

import (
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
	"github.com/rezzminator/professor/pfm/internal/update"
)

// answerRetiredCommand answers a retired `pfm {command}` with no machine config: an older pfm's chat server as
// itself, else from the clone's retired list, one stderr line naming the successor and the port step, exit 2. False:
// a command not retired, or a list it could not read, named only when reportUnread (hooks stay quiet).
func answerRetiredCommand(args []string, stderr io.Writer, reportUnread bool) (int, bool) {
	if code, held := retired.RunChatServer(args, version, stderr); held {
		return code, true
	}
	home, err := paths.Home()
	var lists retired.Lists
	if err == nil {
		lists, err = retired.LoadListsIfPresent(home)
	}
	if err != nil && reportUnread {
		fmt.Fprintf(stderr, "pfm: retired commands unread: %v\n", err)
	}
	name, successor, found := update.RetiredPfmCommand(lists.Names, args[0])
	if err != nil || !found {
		return 0, false
	}
	fmt.Fprintf(stderr, "pfm: %q is retired — run \"%s ...\"; "+
		"port this project's files with \"pfm doctor --project-updates\"\n", name, successor)
	return 2, true
}

// answerUnknownInternal answers a `pfm internal {name}` runInternalEntry has no
// branch for. Hooks and units are the only callers of an internal name, and
// exit 2 is Claude Code's BLOCKING hook code: a hook a different pfm version
// registered (a rollback, a stale binary on PATH) would erase every prompt or
// deny every tool call. So a renamed hook runs its successor, a retired one
// exits 0 silently, and any other name is a non-blocking error that says what
// happened and how to converge.
func answerUnknownInternal(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if successor := retired.RenamedInternalHooks[args[0]]; successor != args[0] &&
		slices.Contains(internalSubcommands, successor) {
		// A session launched before the rename holds the old name in its
		// start-time hooks; the successor keeps the hook's job, in the one obs
		// record hookentry.HookEntries.Job opened under the name the session ran.
		return runInternalEntry(append([]string{successor}, args[1:]...), os.Stdin, stdout, stderr, runtime)
	}
	retiredHook, listsErr := installer.RetiredInternalHook(runtime.Paths.Home, args[0])
	if retiredHook {
		// Install strips it from account settings; a session's start-time hook
		// snapshot still runs it, and no install can clear that. Silent
		// success: hook stdout becomes prompt context, stderr a warning.
		return 0
	}
	fmt.Fprintf(
		stderr,
		"pfm internal: unknown subcommand %q — registered by a different pfm version than this binary (%s); run `pfm install --yes` with the binary you intend to keep\n",
		args[0],
		config.DisplayVersion(version),
	)
	if listsErr != nil {
		fmt.Fprintf(stderr, "pfm internal: retired hooks unread: %v\n", listsErr)
	}
	return 1
}
