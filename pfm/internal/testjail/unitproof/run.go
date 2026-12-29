package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// proof is one run: where, over what, through which process door.
type proof struct {
	pfm, out string
	packages []string
	env      paths.Env
	runner   deps.Runner
	self     string // this program, go test -exec's wrapper
	tagged   bool   // the binaries carry the jail tag and run their unit half (testUnits)
}

// proveUnits runs the proof over args (`[--out DIR] [package…]`) and prints its verdict, the last line.
func proveUnits(pfm string, args []string) int {
	self, err := os.Executable()
	if err != nil {
		return blindRun(fmt.Errorf("name this program: %w", err))
	}
	p := proof{pfm: pfm, env: paths.OSEnv{}, runner: deps.RealRunner{}, self: self, tagged: testjail.Disposable()}
	if err := p.readArguments(args); err != nil {
		return blindRun(err)
	}
	if err := p.testUnits(context.Background()); err != nil {
		return blindRun(err)
	}
	v, err := readVerdict(p.out, tracesCalls)
	if err != nil {
		return blindRun(err)
	}
	fmt.Print(v.report())
	return v.exit()
}

func (p *proof) readArguments(args []string) error {
	for len(args) > 0 {
		switch {
		case args[0] == "--out" && (len(args) == 1 || args[1] == ""):
			return errors.New("--out needs a directory")
		case args[0] == "--out":
			p.out, args = args[1], args[2:]
		case strings.HasPrefix(args[0], "-"):
			return fmt.Errorf("no option %s", args[0])
		default:
			p.packages, args = append(p.packages, args[0]), args[1:]
		}
	}
	if len(p.packages) == 0 {
		p.packages = []string{"./..."}
	}
	return nil
}

func blindRun(err error) int {
	fmt.Println("UNIT-PROOF ERROR " + strings.ReplaceAll(err.Error(), "\n", " "))
	return exitBlind
}

// testUnits prepares out and runs go test over the packages, its event stream in out/tests.json. A failing go
// test is the verdict's to read; an error here is a proof that never started.
//
// Where a jail-tagged binary may run (testjail.Disposable: the fence, a hosted runner) the binaries carry that
// tag, one build for this run and the jail tests' own: PFM_TEST_TIER=unit asks each for its unit half and the
// jail tests are skipped by name. Anywhere else such a binary refuses to run, so the unit tier's own is built.
func (p *proof) testUnits(ctx context.Context) error {
	argv, err := p.goTest()
	if err != nil {
		return err
	}
	repo := filepath.Dir(p.pfm)
	if p.out == "" {
		stamp := fmt.Sprintf("%s-%d", time.Now().UTC().Format("20060102T150405Z"), os.Getpid())
		p.out = filepath.Join(paths.SystemTempDir(), strings.TrimPrefix(filepath.Base(repo), "."), "unit-proof", stamp)
	}
	if err := p.makeOut(); err != nil {
		return err
	}
	for i := range argv { // out is final only now
		argv[i] = strings.ReplaceAll(argv[i], "{out}", p.out)
	}
	if err := p.writeZones(ctx, repo); err != nil {
		return err
	}
	if err := p.writeJailTests(ctx); err != nil {
		return err
	}
	if err := plantAmbient(p.out, p.env.Get("PATH")); err != nil {
		return err
	}
	events, err := os.Create(filepath.Join(p.out, "tests.json"))
	if err != nil {
		return fmt.Errorf("keep the test events: %w", err)
	}
	complaints, err := os.Create(filepath.Join(p.out, "go.stderr"))
	if err != nil {
		return errors.Join(fmt.Errorf("keep go's complaints: %w", err), events.Close())
	}
	environment := deps.EnvironmentWith("PFM_TEST_ARTIFACT_DIR", testProfiles(p.out))
	if p.tagged {
		environment = append(environment, paths.EnvTestTier+"="+paths.TestTierUnit)
	}
	process, err := p.runner.Start(ctx, argv, deps.StartOptions{
		Dir: p.pfm, Env: environment,
		Stdout: events, Stderr: complaints,
	})
	if err == nil {
		if waitErr := process.Wait(); waitErr != nil && deps.ExitCode(waitErr) < 0 {
			err = fmt.Errorf("go test: %w", waitErr)
		}
	}
	return errors.Join(err, events.Close(), complaints.Close())
}

var positive = regexp.MustCompile(`^[1-9]\d*$`)

// goTest is the go command of the run, the one place a flag of its build or its tests is set; `{out}` stands
// for the run's directory. Its -p is the unit tier's package concurrency (pfm/Makefile TESTFLAGS) where the
// fence sets it: go's own default is every CPU, and the proof runs beside other steps in the gate.
// UNIT_PROOF_TESTFLAGS, the caller's own go test flags, comes after these, so it wins.
func (p *proof) goTest() ([]string, error) {
	argv := []string{"go", "test"}
	if p.tagged {
		argv = append(argv, "-tags", "jail")
	}
	argv = append(argv, "-count=1", "-json", "-timeout", "60m")
	if jobs := p.env.Get("PFM_FENCE_TEST_P"); jobs != "" {
		if !positive.MatchString(jobs) {
			return nil, fmt.Errorf("PFM_FENCE_TEST_P must be a positive integer (got '%s')", jobs)
		}
		argv = append(argv, "-p", jobs)
	}
	argv = append(argv, strings.Fields(p.env.Get("UNIT_PROOF_TESTFLAGS"))...)
	return append(append(argv, "-exec", "'"+p.self+"' exec '{out}'"), p.packages...), nil
}

// makeOut creates out, refusing one that holds files, and makes it physical.
func (p *proof) makeOut() error {
	if held, err := os.ReadDir(p.out); err == nil && len(held) > 0 {
		return fmt.Errorf("out directory %s already holds files", p.out)
	}
	if err := os.MkdirAll(p.out, 0o755); err != nil {
		return fmt.Errorf("cannot create out directory %s: %w", p.out, err)
	}
	absolute, err := filepath.Abs(p.out)
	if err == nil {
		absolute, err = filepath.EvalSymlinks(absolute)
	}
	if err != nil {
		return fmt.Errorf("resolve out directory %s: %w", p.out, err)
	}
	p.out = absolute
	return nil
}

// writeZones asks go for its root and git for every checkout file it does not ignore.
func (p *proof) writeZones(ctx context.Context, repo string) error {
	goroot, err := p.runner.Run(ctx, []string{"go", "env", "GOROOT"}, deps.RunOptions{Dir: p.pfm})
	if err == nil && goroot.ExitCode != 0 {
		err = fmt.Errorf("exit %d: %s", goroot.ExitCode, goroot.Stderr)
	}
	if err != nil {
		return fmt.Errorf("go env failed: %w", err)
	}
	systmp, err := filepath.EvalSymlinks(paths.SystemTempDir())
	if err != nil {
		return fmt.Errorf("resolve the system temp directory: %w", err)
	}
	argv := []string{"git", "-C", repo}
	if gitDir, ok := paths.DevRepoGitDir(repo); ok {
		argv = append(argv, "--git-dir="+gitDir, "--work-tree="+repo, "-c", "safe.directory="+repo)
	}
	argv = append(argv, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	files, err := p.runner.Run(ctx, argv, deps.RunOptions{})
	if err == nil && (files.ExitCode != 0 || len(files.Stdout) == 0) {
		err = fmt.Errorf("exit %d: %s", files.ExitCode, files.Stderr)
	}
	if err != nil {
		return fmt.Errorf("the checkout file list of %s is unreadable: %w", repo, err)
	}
	z := zones{checkout: repo, goroot: strings.TrimSpace(string(goroot.Stdout)), systmp: systmp}
	return z.write(p.out, files.Stdout)
}

// answer is the output of a command that ended well in the module's directory.
func (p *proof) answer(ctx context.Context, argv []string) ([]byte, error) {
	result, err := p.runner.Run(ctx, argv, deps.RunOptions{Dir: p.pfm})
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return result.Stdout, err
}
