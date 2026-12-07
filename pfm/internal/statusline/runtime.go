package statusline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/usagehook"
)

// RefreshKind names one detached cache refresher the render path may arm.
type RefreshKind string

const (
	RefreshKindCodex RefreshKind = "gpt"
	// RefreshKindPaced is one chat's paced render worker (Paced.Work).
	RefreshKindPaced RefreshKind = "paced"
)

// CommandRunner is the small read-only command seam used by the git segment.
type CommandRunner interface {
	Output(context.Context, string, ...string) ([]byte, error)
}

type commandRunner struct{}

type commandExitError struct {
	code   int
	stderr string
}

func (err *commandExitError) Error() string {
	return fmt.Sprintf("exit status %d: %s", err.code, err.stderr)
}

func (commandRunner) Output(
	ctx context.Context,
	name string,
	args ...string,
) ([]byte, error) {
	// ProcessGroup lets the deadline kill descendants (git is macOS's xcrun
	// shim, whose real git would otherwise orphan and pin the pipes); WaitDelay
	// caps Wait if one escapes the group.
	options := deps.RunOptions{ProcessGroup: true, WaitDelay: 250 * time.Millisecond}
	if name == "git" {
		// The non-repository diagnostic is a Git protocol distinction, not a
		// translated message to display. Keep it stable for classification.
		options.Env = append(os.Environ(), "LC_ALL=C")
	}
	binary, err := deps.Resolve(name)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", name, err)
	}
	result, err := obs.Runner(deps.RealRunner{}).
		Run(ctx, append([]string{binary}, args...), options)
	if err == nil && result.ExitCode != 0 {
		err = &commandExitError{code: result.ExitCode, stderr: strings.TrimSpace(string(result.Stderr))}
	}
	if err != nil {
		return nil, err
	}
	return result.Stdout, nil
}

// Runtime holds every environmental input to a render. Tests replace all of
// them, so no fixture reads a live socket, account, cache, process tree, or
// repository.
type Runtime struct {
	contextCatalog *contextCatalog
	Now            func() time.Time

	Home          string
	ConfigDir     string
	CacheDir      string
	RateLimitDir  string
	SIDDir        string
	TmuxDir       string
	ProcRoot      string
	Columns       int
	UID           int
	AccountDirs   map[string]int
	AccountEmojis map[int]string
	Engine        pfmengine.ID

	// A non-nil Env is a closed test environment. Nil reads the real process environment.
	Env map[string]string

	// StateDB is the fleet database the config loader resolved — --config,
	// then PFM_CONFIG, then the clone marker's state.db, else the default.
	// PFM_STATE_DB still overrides it. ConfigError is that load's failure.
	StateDB     string
	ConfigError error

	Command CommandRunner
	Spawn   func(RefreshKind) error

	// Prices is the machine's served price table (LoadServedPrices); nil
	// leaves the main line's own dollars unpriced, "$?".
	Prices *pricing.Prices

	// Warn takes the render's diagnostic lines; nil is os.Stderr. Every line
	// also reaches the activity log (loggedWarn).
	Warn io.Writer

	// scans resumes the render's whole-transcript folds under CacheDir; set
	// once by normalized, so its budget starts with the render.
	scans transcriptScans
}

func DefaultRuntime(id pfmengine.ID) (Runtime, error) {
	resolved, err := paths.Resolve()
	if err != nil {
		return Runtime{}, err
	}
	env := paths.OSEnv{}
	columns, _ := strconv.Atoi(env.Get("COLUMNS"))
	descriptor := pfmengine.MustLookup(id)
	configDir := env.Get(pfmengine.MustLookup(pfmengine.Claude).HomeEnv)
	if id == pfmengine.Codex {
		configDir = env.Get(descriptor.HomeEnv)
		if configDir == "" {
			configDir = resolved.FirstRoot(pfmengine.Codex)
		}
	} else if configDir == "" {
		configDir = filepath.Join(resolved.Home, ".claude")
	}
	cacheDir := filepath.Dir(CodexStatuslineCachePath(env.Get(paths.EnvHome), engineaccount.LaunchUID()))
	rateDir := usagehook.ClaudeRateLimitDir(env.Get(paths.EnvHome))
	return Runtime{
		Now:          clock.Real.Now,
		Home:         resolved.Home,
		ConfigDir:    configDir,
		CacheDir:     cacheDir,
		RateLimitDir: rateDir,
		SIDDir:       resolved.SIDDir,
		TmuxDir:      resolved.TmuxDir,
		ProcRoot:     resolved.ProcRoot,
		Columns:      columns,
		UID:          engineaccount.LaunchUID(),
		Engine:       id,
		Command:      commandRunner{},
	}, nil
}

// EngineFromEnvironment resolves the current seat, not merely its parent.
// A live Codex thread is authoritative even when a Codex-launched Claude child
// inherited CODEX_HOME; an explicit Claude config otherwise wins that tie.
var ErrNoEngineInEnvironment = errors.New("no engine in environment")

func EngineFromEnvironment(getenv func(string) string) (pfmengine.ID, error) {
	for _, id := range pfmengine.All() {
		d := pfmengine.MustLookup(id)
		if d.SessionEnv != "" && strings.TrimSpace(getenv(d.SessionEnv)) != "" {
			return id, nil
		}
	}
	for _, id := range pfmengine.All() {
		d := pfmengine.MustLookup(id)
		if id == pfmengine.Claude && claudelaunch.InheritedConfigDir(getenv) {
			// The login default names no seat: a real Claude seat carries its
			// session id, matched above.
			continue
		}
		if d.HomeEnv != "" && strings.TrimSpace(getenv(d.HomeEnv)) != "" {
			return id, nil
		}
	}
	return "", ErrNoEngineInEnvironment
}

// CodexStatuslineCachePath is the one filesystem rule for the Codex App Server limits
// cache. Production uses the host temp directory; a PFM_HOME jail keeps the
// cache inside that jail. The cc-gpt-usage name is a legacy on-disk contract.
func CodexStatuslineCachePath(jailHome string, uid int) string {
	return filepath.Join(paths.TempBase(jailHome), "cc-gpt-usage-"+strconv.Itoa(uid)+".json")
}

// UseConfig takes the state database and any load error from the machine
// runtime the config loader produced, so a render never re-resolves either,
// and loads the machine's served price table, its failure told on stderr.
func (runtime *Runtime) UseConfig(machine pfmconfig.Runtime, stderr io.Writer) {
	runtime.StateDB = machine.Paths.StateDB
	runtime.ConfigError = machine.ConfigError
	runtime.Prices = LoadServedPrices(machine.Paths.Home, machine.Config.Path, stderr, "pfm statusline")
}

func (runtime Runtime) getenv(name string) string {
	if runtime.Env != nil {
		return runtime.Env[name]
	}
	return paths.OSEnv{}.Get(name)
}

func (runtime Runtime) now() time.Time {
	if runtime.Now != nil {
		return runtime.Now()
	}
	return clock.Real.Now()
}

func (runtime Runtime) normalized() Runtime {
	if runtime.Engine == "" {
		runtime.Engine = pfmengine.Claude
	}
	if runtime.Home == "" {
		runtime.Home, _ = paths.OSEnv{}.Home()
	}
	if runtime.ConfigDir == "" {
		runtime.ConfigDir = filepath.Join(runtime.Home, ".claude")
	}
	if runtime.CacheDir == "" {
		runtime.CacheDir = paths.TempRoot()
	}
	if runtime.RateLimitDir == "" {
		runtime.RateLimitDir = filepath.Join(runtime.CacheDir, "cc-rate-limits")
	}
	if runtime.SIDDir == "" {
		// The SID rendezvous every hook and resolver reads: PFM_SID_DIR, else
		// the host-wide one. A cache directory or TMPDIR never moves it.
		runtime.SIDDir = paths.SIDDirFrom(runtime.pathsEnv())
	}
	if runtime.TmuxDir == "" {
		runtime.TmuxDir = paths.TmuxDirOf(runtime.CacheDir, runtime.UID)
	}
	if runtime.Command == nil {
		runtime.Command = commandRunner{}
	}
	runtime.Warn = loggedWarn(runtime.Warn)
	if runtime.scans.warn == nil { // once: a second normalize must not restart the budget
		runtime.scans = newTranscriptScans(runtime.CacheDir, runtime.Warn)
	}
	if runtime.contextCatalog == nil {
		runtime.contextCatalog = newContextCatalog(runtime.Home, runtime.getenv, runtime.now(), runtime.Warn)
	}
	return runtime
}

// warnLog is a Warn writer that already copies its lines to the activity log.
type warnLog struct{ io.Writer }

// loggedWarn is warn (os.Stderr when nil) whose every line also lands in the
// activity log as a statusline.warn record: the detached render worker's
// stderr is read by nobody. A writer already logged is returned as it is.
func loggedWarn(warn io.Writer) io.Writer {
	if _, logged := warn.(warnLog); logged {
		return warn
	}
	if warn == nil {
		warn = os.Stderr
	}
	return warnLog{io.MultiWriter(warn, obs.WarnLines(context.Background(), "statusline.warn"))}
}
