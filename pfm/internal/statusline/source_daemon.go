package statusline

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/binwatch"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// daemonSources is every source the daemon serves: a new built-in one is one
// line here, the machine's own commands follow.
func daemonSources(machine pfmconfig.Config, home string, runner deps.Runner) []source.Source {
	sources := []source.Source{
		gitSource(commandRunner{}),
		CodexQuotaSource(codexBinaries(machine)),
	}
	for _, spec := range machine.Statusline.Sources {
		sources = append(sources, commandSource(runner, home, spec))
	}
	return sources
}

// daemonInputs is what of the machine config the daemon's sources are built
// from: an edit changing none of it needs no restart.
func daemonInputs(machine pfmconfig.Config) any {
	binary := codexBinaries(machine)
	codex := map[string]string{"": binary("")}
	for _, account := range machine.CodexAccounts {
		codex[account.Home] = binary(account.Home)
	}
	return []any{machine.Statusline.Sources, codex}
}

// configWatch reports that the machine config changed under the daemon.
type configWatch struct {
	runtime pfmconfig.Runtime
	log     io.Writer
	seen    []filestamp.Stamp
	told    string // the last fault told
}

// changed reads the config again once its file moved. An edit that does not
// load is told once and changes nothing: the daemon keeps what it runs.
func (watch *configWatch) changed() bool {
	if watch.runtime.Config.Path == "" {
		return false
	}
	stamps, err := stampFiles([]string{watch.runtime.Config.Path})
	if err != nil {
		watch.tell(err)
		return false
	}
	if slices.Equal(stamps, watch.seen) {
		return false
	}
	watch.seen = stamps
	edited, err := watch.runtime.Reload()
	if err != nil {
		watch.tell(err)
		return false
	}
	watch.told = ""
	return !reflect.DeepEqual(daemonInputs(watch.runtime.Config), daemonInputs(edited.Config))
}

func (watch *configWatch) tell(err error) {
	if watch.told == err.Error() {
		return
	}
	watch.told = err.Error()
	fmt.Fprintf(watch.log, "pfm internal %s: keeping the running sources: %v\n", source.Verb, err)
}

// stopRequests is a context an interrupt or a SIGTERM ends. settle stops
// listening and returns the context's error: a signal that came before is in
// it, one that comes later kills the process. An exec right after settle
// therefore loses none, which would leave a daemon nobody can stop: the new
// image knows nothing of a signal the old one only remembered.
func stopRequests() (ctx context.Context, settle func() error) {
	ctx, cancel := context.WithCancel(context.Background())
	signals, heard := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(heard)
		if _, told := <-signals; told {
			cancel()
		}
	}()
	return ctx, sync.OnceValue(func() error {
		signal.Stop(signals) // returns once every signal caught so far is in the channel
		close(signals)
		<-heard
		return ctx.Err()
	})
}

// SourceEntry is `pfm internal statusline-source [--detached]`, the source
// daemon: a service manager runs it plain, a render detached.
func SourceEntry(args []string, stderr io.Writer, machine pfmconfig.Runtime, env paths.Env) int {
	flags := cli.NewFlagSet(
		"internal "+source.Verb,
		"usage: pfm internal "+source.Verb+" [--"+source.DetachedFlag+"]",
		stderr,
	)
	detached := flags.Bool(source.DetachedFlag, false, "started by a render where no service runs the daemon")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	image, err := binwatch.OwnImage()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal %s: %v\n", source.Verb, err)
		return 1
	}
	ctx, settle := stopRequests()
	defer settle() //nolint:errcheck // the process leaves, told to or not
	log := loggedWarn(stderr)
	inherited, started, err := source.InheritedListener(env)
	if err != nil {
		fmt.Fprintf(log, "pfm internal %s: binding a new socket: %v\n", source.Verb, err)
	}
	if started != "" {
		image.Started = started
	}
	seen := image.Started // the installed build the last look for a new one saw
	home := machine.Paths.Home
	config := &configWatch{runtime: machine, log: log}
	sources := daemonSources(machine.Config, home, obs.Runner(deps.RealRunner{}))
	return source.Server{
		Daemon: source.NewDaemon(sources, clock.Real, log), Socket: source.Socket(home),
		Detached: *detached, Managed: sourceManaged(home, env),
		Replaced: func() (bool, error) {
			stamp, err := image.Stamp()
			if err != nil {
				return false, err
			}
			seen = stamp
			return stamp != image.Started, nil
		},
		Reconfigured: config.changed,
		Continue: func(listener *net.UnixListener) error {
			if err := settle(); err != nil {
				return err
			}
			return source.Continue(listener, image.Path, seen, syscall.Exec)
		},
		Inherited: inherited,
		Clock:     clock.Real, Log: log,
	}.Run(ctx)
}

// NewSourceReader asks home's source daemon for every render of one process,
// starting it through runner where no service manager runs it.
func NewSourceReader(home string, env paths.Env, runner deps.Runner, warn io.Writer) *source.Reader {
	socket := source.Socket(home)
	starter := source.Starter{
		Socket: socket, Managed: sourceManaged(home, env), Clock: clock.Real,
		Spawn: func() error { return SpawnDetached(RefreshKindSource, runner) },
	}
	return &source.Reader{Socket: socket, Start: starter.Start, Warn: loggedWarn(warn)}
}

func sourceManaged(home string, env paths.Env) func() bool {
	runtimeDir := env.Get("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return func() bool { return source.Managed(servicemanager.Native(), home, runtimeDir) }
}
