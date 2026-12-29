// Package chatmemory holds the programs each live chat starts, together, to chat.memoryLimitGB: every chat's
// processes sit in one scope of the systemd user manager, its jobs in a group of their own there, whose memory
// limit the kernel enforces, so a job dies without the chat's engine. The jobs a chat left behind that nobody can
// need any more are ended.
//
//   - chatmemory.go: Entry, `pfm internal chat-memory`; Keeper and its Pass, one look at every chat.
//   - look.go: what a pass reads again and what it keeps from the one before.
//   - young.go: the new processes, and when each is read again.
//   - table.go: the process table.
//   - chats.go: which chats run, and the engine of each.
//   - hosts.go: which process hosts a chat, and whose it is.
//   - members.go: which process is whose chat's.
//   - scopes.go: the scopes there are and their limits; Lift, no limit on any.
//   - place.go: moving processes into them.
//   - slice.go: all chats' share of the processor beside the user's services.
//   - part.go: a scope's two groups, chat and jobs: who belongs in which, and how much jobs may hold.
//   - spare.go: which process of a chat the kernel kills first.
//   - report.go: naming what the kernel killed.
//   - leftovers.go: which jobs nobody owns any more are to end: in a deleted folder or a temporary one.
//   - leftoversend.go: the signals that end them, and the log of each.
//   - state.go: what a restart must not lose.
//   - message.go: the words and telling the chat.
//   - preview.go: --dry-run, a pass that only prints.
//   - coverage.go: ChatsHeld, which live chats the limit holds, for doctor.
package chatmemory

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/binwatch"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// Verb is the `pfm internal` verb the service runs.
const Verb = "chat-memory"

const (
	restInterval = 2 * time.Second
	// tightInterval paces the passes while a chat holds over half its limit: what the kernel kills next
	// must be known before it dies.
	tightInterval = time.Second
	// gcPercent lets the few megabytes a pass leaves behind pile up: collecting them was a sixth of the cost.
	gcPercent = 400
)

// Keeper is what the passes remember of the chats they keep.
type Keeper struct {
	Runtime config.Runtime
	Groups  gather.Cgroups
	Runner  servicemanager.Runner
	Clock   clock.Clock
	Log     io.Writer // every line; the service manager's journal keeps it
	Alarm   io.Writer // the faults and the kills again, pfm's own log; nil for none
	Env     paths.Env
	UID     int
	Door    gather.Door // signals what a chat left behind
	// Send gives a chat a message; its error leaves the message for a later try.
	Send func(ctx context.Context, target, message string) error
	// Only, when not 0, is the one chat host a pass may touch.
	Only int
	// State keeps what a next Keeper must know of the kills and of what chats left behind; "" keeps nothing.
	State string
	// Preview prints what a pass would do and does nothing. Runner and Groups.Write must be a preview's too.
	Preview bool

	// born tells the pids given out lately, known false where only a listing of all processes does.
	born     func() (pids []int, known bool, err error)
	last     look
	sweeping bool // this pass reads everything anew

	saved   []byte // what State holds
	config  filestamp.Stamp
	scopes  map[string]*scope  // by unit name
	origins map[string]string  // the unit each chat was started in, by its scope's name
	weighed map[processKey]int // the kill score each process was given
	// newcomers is the most a process held that this pass moved into the jobs of each scope.
	newcomers map[string]uint64
	ended     map[string]time.Time    // since when each scope is seen without its chat
	leftovers map[processKey]leftover // the jobs nobody owns
	enforced  bool                    // a pass has already held the limit
	noPolicy  bool                    // this systemd knows no OOMPolicy on a scope
	noWeight  bool                    // the slice's processor weight cannot be read
	tight     bool                    // a chat holds over half its limit
	sent      chan delivery
	inFlight  int
	faults    []error
	told      map[string]bool
}

// fault keeps err, each of several joined ones by itself: what is told once goes by its own text.
func (keeper *Keeper) fault(err error) {
	several, _ := err.(interface{ Unwrap() []error })
	if several != nil && errors.Join(several.Unwrap()...).Error() == err.Error() {
		for _, one := range several.Unwrap() {
			keeper.fault(one)
		}
	} else if err != nil {
		keeper.faults = append(keeper.faults, err)
	}
}

// settled ends a pass: its faults, each told once until a sweep, which looks at everything, no longer meets it.
func (keeper *Keeper) settled() error {
	told := map[string]bool{}
	if !keeper.sweeping {
		told = maps.Clone(keeper.told)
	}
	for _, err := range keeper.faults {
		if text := err.Error(); !told[text] {
			told[text] = true
			if !keeper.told[text] {
				keeper.warn("%s", text)
			}
		}
	}
	err := errors.Join(keeper.faults...)
	keeper.told, keeper.faults = told, nil
	return err
}

func (keeper *Keeper) log(format string, values ...any) {
	fmt.Fprintf(keeper.Log, "pfm internal "+Verb+": "+format+"\n", values...)
}

func (keeper *Keeper) warn(format string, values ...any) {
	keeper.log(format, values...)
	if keeper.Alarm != nil {
		fmt.Fprintf(keeper.Alarm, format+"\n", values...)
	}
}

// limitGB is the configured limit, read again once the file changed. An edit that does not load keeps the old.
func (keeper *Keeper) limitGB() int {
	path := keeper.Runtime.Config.Path
	if path == "" {
		return keeper.Runtime.Config.Chat.MemoryLimitGB
	}
	stamp, err := filestamp.Of(path)
	if err == nil && stamp != keeper.config {
		var edited config.Runtime
		if edited, err = keeper.Runtime.Reload(); err == nil {
			keeper.Runtime, keeper.config = edited, stamp
		}
	}
	if err != nil {
		keeper.fault(fmt.Errorf("keeping the limit of %d GB: %w", keeper.Runtime.Config.Chat.MemoryLimitGB, err))
	}
	return keeper.Runtime.Config.Chat.MemoryLimitGB
}

func (keeper *Keeper) start() {
	if keeper.scopes == nil {
		keeper.scopes, keeper.origins = map[string]*scope{}, map[string]string{}
		keeper.weighed, keeper.newcomers = map[processKey]int{}, map[string]uint64{}
		keeper.ended, keeper.leftovers = map[string]time.Time{}, map[processKey]leftover{}
		keeper.sent = make(chan delivery, 1)
		if keeper.born == nil {
			keeper.born = (&gather.Births{Proc: keeper.Groups.Proc}).Look
		}
	}
}

// Pass looks at every chat once: its processes into its scope and each into its part of it, the jobs to the
// limit, the engine last to be killed, what the kernel killed since the pass before told, and what chats left
// behind ended. What failed is told and returned; the rest of the pass goes on. Most passes read little: look.go.
func (keeper *Keeper) Pass(ctx context.Context) error {
	keeper.start()
	keeper.collect()
	limit := uint64(keeper.limitGB()) << 30
	found, table := keeper.see(limit)
	if table == nil {
		return keeper.settled()
	}
	if keeper.Only != 0 {
		maps.DeleteFunc(found, func(name string, _ held) bool {
			return !strings.HasPrefix(name, fmt.Sprintf("%s%d-", scopePrefix, keeper.Only))
		})
	}
	table.own = ownPrograms(keeper.Runtime.Paths.Home, keeper.Env)
	inside := table.inside(keeper.UID)
	keeper.fault(table.ownScopes(gather.InstallAt(keeper.Runtime.Paths.Home), found, inside, func(name string) bool {
		return keeper.scopes[name] != nil
	}))
	if limit == 0 {
		keeper.lift(ctx, table, found, inside)
		return keeper.settled()
	}
	chats, err := table.chats(keeper.Runtime)
	keeper.fault(err)
	keeper.last.chats = chats
	if keeper.Only != 0 {
		if chats = only(chats, keeper.Only); len(chats) == 0 {
			keeper.fault(fmt.Errorf("pid %d hosts no live chat of this install", keeper.Only))
			return keeper.settled()
		}
	}
	keeper.report(ctx, table, chats, found, limit)
	clear(keeper.newcomers)
	living := map[string]*chat{}
	for _, chat := range chats {
		living[chat.scope()] = chat
		keeper.place(ctx, table, chat, found, limit)
	}
	// What an ended chat left running. A host that lives is a chat's that could not be told: its engine is no job.
	hosted := table.hostedScopes()
	for name, has := range found {
		if !hosted[name] && has.jobs == nil && len(inside[name]) > 0 {
			keeper.split(table, nil, name, found)
		}
	}
	if keeper.Only == 0 {
		for _, carrier := range table.carriers {
			keeper.free(ctx, table, carrier)
		}
	}
	keeper.weighSlice(ctx, len(chats)+len(found) > 0)
	inside = table.inside(keeper.UID) // as the moves left it
	for name, chat := range living {
		if found[name].jobs != nil {
			keeper.sort(table, chat, inside[name])
		}
	}
	for name, has := range found {
		keeper.hold(ctx, name, has, limit)
	}
	for _, chat := range chats {
		keeper.weigh(table, chat, inside[chat.scope()])
	}
	keeper.remember(inside, found, limit)
	if keeper.sweeping {
		keeper.endLeftovers(table, chats, found)
	}
	keeper.forget(table, found)
	keeper.enforced = true
	return keeper.settled()
}

func only(chats []*chat, pid int) []*chat {
	for index := range chats {
		if chats[index].host.pid == pid {
			return chats[index : index+1]
		}
	}
	return nil
}

// Entry is `pfm internal chat-memory`, the service that keeps every chat under chat.memoryLimitGB.
func Entry(args []string, stdout, stderr io.Writer, runtime config.Runtime, runner deps.Runner, env paths.Env) int {
	flags := cli.NewFlagSet("internal "+Verb,
		"usage: pfm internal "+Verb+" [--once] [--only <host pid>] [--dry-run]", stderr)
	once := flags.Bool("once", false, "make one pass and leave")
	only := flags.Int("only", 0, "touch the chat hanging on this pid alone")
	preview := flags.Bool("dry-run", false, "print what one pass would do")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	noChat := *only < 0
	flags.Visit(func(set *flag.Flag) { noChat = noChat || set.Name == "only" && *only == 0 })
	if flags.NArg() != 0 || noChat {
		flags.Usage()
		return 2
	}
	if servicemanager.Native() != servicemanager.KindSystemd {
		fmt.Fprintf(stderr, "pfm internal %s: a chat's memory can be limited only under systemd on Linux\n", Verb)
		return 1
	}
	image, err := binwatch.OwnImage()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal %s: %v\n", Verb, err)
		return 1
	}
	debug.SetGCPercent(gcPercent)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	keeper := &Keeper{
		Runtime: runtime, Runner: runner, Clock: clock.Real, UID: servicemanager.UID(), Only: *only, Preview: *preview,
		Log: stderr, Alarm: obs.WarnLines(ctx, "chatmemory.warn"), Env: env,
		Door: gather.NewDoor(gather.NewProcFS("")),
	}
	if *preview {
		keeper.Log, keeper.Alarm = stdout, nil
		keeper.Runner, keeper.Groups.Write = previewRunner{stdout}, previewWrite(stdout)
	}
	if !*once || *preview { // a preview reads since when things are as they are, and writes nothing
		keeper.State = statePath(runtime.Paths)
	}
	keeper.Send = keeper.sender(runner, env, stderr)
	return keeper.run(ctx, *once || *preview, image.Replaced)
}

// run makes passes until ctx ends or an install replaced this program.
func (keeper *Keeper) run(ctx context.Context, once bool, replaced func() (bool, error)) int {
	keeper.start()
	keeper.fault(keeper.load())
	for {
		err := keeper.Pass(ctx)
		keeper.keep()
		if once {
			keeper.settle(ctx)
			if err == nil && keeper.Runtime.Config.Chat.MemoryLimitGB == 0 {
				keeper.log("%s is not set: no chat is limited", config.KeyChatMemoryLimitGB)
			}
			if err != nil {
				return 1
			}
			return 0
		}
		moved, err := replaced()
		if err != nil {
			keeper.log("%v", err)
			return 1
		}
		if moved {
			keeper.log("own executable was replaced by a new build; leaving so the next one runs it")
			keeper.leave(ctx)
			return binwatch.ExitReplaced
		}
		pause := restInterval
		if keeper.tight {
			pause = tightInterval
		}
		if keeper.Clock.Sleep(ctx, pause) != nil {
			keeper.leave(ctx)
			return 0
		}
	}
}
