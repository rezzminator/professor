package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

const (
	// meterPlugin records the usage-meter readings of a status-line payload.
	meterPlugin = "callmeter"
	// meterTimeout bounds one run of its meter; past it the process group dies.
	meterTimeout = 10 * time.Second
)

// Meter hands a chat's Claude status-line payload to the callmeter plugin's
// `meter` subcommand, on the paced worker alone: beside the render, never in
// it. The child inherits the worker's environment, which names the seat.
type Meter struct {
	configDir string
	runner    deps.Runner
	timeout   time.Duration
	warn      io.Writer

	mu      sync.Mutex
	running bool
	runs    sync.WaitGroup
}

// MeterFor is the meter of runtime's seat, nil for an engine whose payload
// carries no Claude usage meter. A nil runner runs real processes.
func MeterFor(runtime Runtime, runner deps.Runner) *Meter {
	if runtime.Engine != pfmengine.Claude {
		return nil
	}
	if runner == nil {
		runner = obs.Runner(deps.RealRunner{})
	}
	return &Meter{
		configDir: runtime.ConfigDir,
		runner:    runner,
		timeout:   meterTimeout,
		warn:      loggedWarn(runtime.Warn),
	}
}

// Metered is paced whose every render also offers its payload to meter; the
// readings last sent are kept in {Key}.meter beside the chat's cached line. A
// nil meter changes nothing.
func (paced Paced) Metered(meter *Meter) Paced {
	if meter == nil {
		return paced
	}
	render, files := paced.Render, paced
	paced.Render = func(raw []byte) (string, error) {
		if dir, err := files.dir(); err != nil {
			fmt.Fprintf(meter.warn, "statusline: meter: %v\n", err)
		} else {
			meter.start(filepath.Join(dir, files.Key+".meter"), raw)
		}
		return render(raw)
	}
	return paced
}

// WorkMetered is the detached worker behind `pfm statusline --paced`: Work over
// paced metered by meter (nil: unmetered), ended too when this executable or
// the machine config is replaced, so the next front starts one that renders
// with the new binary and config. It waits for a meter run still in flight.
func (paced Paced) WorkMetered(meter *Meter, configPath string) error {
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err != nil {
		return fmt.Errorf("resolve pfm executable: %w", err)
	}
	paced.Watch = []string{executable, configPath}
	defer meter.Wait()
	return paced.Metered(meter).Work()
}

// start runs one forward beside the caller. A run still going takes this
// payload's place: the next render offers the readings again.
func (meter *Meter) start(sentPath string, raw []byte) {
	meter.mu.Lock()
	defer meter.mu.Unlock()
	if meter.running {
		return
	}
	meter.running = true
	meter.runs.Add(1)
	go func() {
		defer meter.runs.Done()
		defer func() {
			meter.mu.Lock()
			defer meter.mu.Unlock()
			meter.running = false
		}()
		if err := meter.forward(sentPath, raw); err != nil {
			fmt.Fprintf(meter.warn, "statusline: meter: %v\n", err)
		}
	}()
}

// Wait returns once no run is in flight, at most meter's timeout from now.
func (meter *Meter) Wait() {
	if meter != nil {
		meter.runs.Wait()
	}
}

// forward runs the plugin's meter on raw when its rate_limits differ from the
// ones sentPath records. They are recorded before the run, so a failing plugin
// costs one process a change, never one a render. A payload without readings,
// and a seat without the plugin enabled, are nothing to do.
func (meter *Meter) forward(sentPath string, raw []byte) error {
	var payload struct {
		RateLimits map[string]any `json:"rate_limits"`
	}
	// An undecodable payload is the render's own fault to tell.
	if json.Unmarshal(raw, &payload) != nil || len(payload.RateLimits) == 0 {
		return nil
	}
	readings, err := json.Marshal(payload.RateLimits) // map keys come out sorted
	if err != nil {
		return fmt.Errorf("encode rate limits: %w", err)
	}
	sent, err := os.ReadFile(sentPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the readings last sent: %w", err)
	}
	if bytes.Equal(sent, readings) {
		return nil
	}
	roots, lookupErr := claudeplugin.Roots(meter.configDir, meterPlugin)
	if lookupErr == nil && (len(roots) == 0 || roots[0].Dir == "") { // Dir "": enabled, never installed
		return nil
	}
	if err := atomicfile.Write(sentPath, readings, 0o600); err != nil {
		return fmt.Errorf("record the readings sent: %w", err)
	}
	if lookupErr != nil {
		return fmt.Errorf("find the %s plugin: %w", meterPlugin, lookupErr)
	}
	script := filepath.Join(roots[0].Dir, "libexec", meterPlugin)
	ctx, cancel := context.WithTimeout(context.Background(), meter.timeout)
	defer cancel()
	// The meter copies its stdin to stdout: only a head is kept, and dropped.
	result, err := meter.runner.Run(ctx, []string{script, "meter"}, deps.RunOptions{
		Stdin:        raw,
		ProcessGroup: true,
		WaitDelay:    time.Second,
		OutputLimit:  4096,
	})
	// Its wrapper exits 0 when its binary cannot run, saying so on stderr alone.
	if err != nil || result.ExitCode != 0 || len(result.Stderr) != 0 {
		return errors.Join(err, errors.New(script+" meter: exit "+strconv.Itoa(result.ExitCode)+": "+
			string(result.Stderr)))
	}
	return nil
}
