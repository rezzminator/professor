package installer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/enginesync"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

type missingGitOutputRunner struct{}

func (missingGitOutputRunner) Run(context.Context, string, ...string) error {
	return errors.New("Run not scripted")
}

func (missingGitOutputRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return nil, &exec.Error{Name: "git", Err: exec.ErrNotFound}
}

var (
	_ CommandRunner = missingGitOutputRunner{}
	_ OutputRunner  = missingGitOutputRunner{}
)

// An absent marker is a named skip and an unusable one names the recorded clone: neither prints nothing,
// and a marker that cannot be read is an error, never folded into the skip.
func TestReportSourceRepoMarker(t *testing.T) {
	t.Parallel()
	const skipAbsent = "source repository not found — run pfm install from inside your Professor clone or set PFM_SOURCE_REPO; pfm init and pfm update read it"
	vanished := func(t *testing.T, home string) string {
		clone := filepath.Join(t.TempDir(), "moved-away")
		makeDirs(t, clone)
		must(t, paths.WriteSourceRepoMarker(home, clone))
		must(t, os.Remove(clone))
		return clone
	}
	for _, tc := range []struct {
		name        string
		seed        func(t *testing.T, home string) string
		ok, skipped int
		wantErr     bool
		want        func(clone string) []string
		exact       bool
	}{
		{name: "present", seed: func(t *testing.T, home string) string {
			must(t, paths.WriteSourceRepoMarker(home, t.TempDir()))
			return ""
		}, ok: 1, want: func(string) []string { return []string{"ok", "kept:"} }},
		{
			name: "absent", seed: func(*testing.T, string) string { return "" }, skipped: 1,
			want: func(string) []string { return []string{skipAbsent} },
		},
		{name: "a directory in its place", seed: func(t *testing.T, home string) string {
			makeDirs(t, paths.SourceRepoPath(home))
			return ""
		}, wantErr: true},
		{name: "names a vanished clone", seed: vanished, skipped: 1, exact: true, want: func(clone string) []string {
			return []string{"  skip    recorded source repository unusable (inspect recorded source repository " + clone +
				": recorded source repository is unusable: stat " + clone + ": no such file or directory) — rerun pfm " +
				"install from inside your Professor clone or set PFM_SOURCE_REPO; pfm init and pfm update read it\n"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			clone := tc.seed(t, home)
			var stdout bytes.Buffer
			installer := &engine{options: Options{Home: home, Stdout: &stdout}}
			err := installer.reportSourceRepoMarker()
			if (err != nil) != tc.wantErr {
				t.Fatalf("%s: reportSourceRepoMarker() error = %v, want error %t", tc.name, err, tc.wantErr)
			}
			if tc.wantErr && strings.Contains(err.Error(), "not found") {
				t.Fatalf("%s: folded a real error into the absence message: %v", tc.name, err)
			}
			if installer.report.OK != tc.ok || installer.report.Skipped != tc.skipped {
				t.Fatalf("%s: report = %+v, want ok=%d skipped=%d", tc.name, installer.report, tc.ok, tc.skipped)
			}
			if tc.want == nil {
				return
			}
			for _, want := range tc.want(clone) {
				if tc.exact && stdout.String() != want {
					t.Fatalf("%s: stdout = %q\nwant   %q", tc.name, stdout.String(), want)
				}
				if !strings.Contains(stdout.String(), want) {
					t.Fatalf("%s: stdout = %q, want %q", tc.name, stdout.String(), want)
				}
			}
		})
	}
}

// writeUpdateMetadata itself, not only its helper, reports the marker skip: it once said nothing.
func TestWriteUpdateMetadataWithNoSourceRepoReportsTheMarkerSkip(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	var stdout bytes.Buffer
	installer := &engine{options: Options{Home: home, Stdout: &stdout}, apply: true}
	if err := installer.writeUpdateMetadata(); err != nil {
		t.Fatalf("writeUpdateMetadata() error = %v", err)
	}
	want := "  skip    source repository not found — run pfm install from inside your Professor clone or set " +
		"PFM_SOURCE_REPO; pfm init and pfm update read it\n  change  write " + binaryOwnershipPath(home) + "\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q\nwant   %q", stdout.String(), want)
	}
}

// TestInstallSkipsPrePushGateWhenGitIsUnavailable is a REGRESSION test for
// the install-time pre-push probe. A missing git binary is a graceful skip,
// preserving install's documented behavior, even though the runner wraps the
// process lookup failure in exec.ErrNotFound.
func TestInstallSkipsPrePushGateWhenGitIsUnavailable(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	clone := t.TempDir()
	hooks := filepath.Join(clone, ".githooks")
	makeDirs(t, hooks)
	must(t, testjail.WriteExecutableNeverRun(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\nexit 0\n"), 0o700))
	var stdout bytes.Buffer
	installer := &engine{options: Options{
		Home:       home,
		SourceRepo: clone,
		Stdout:     &stdout,
		Runner:     missingGitOutputRunner{},
	}, apply: true}
	if err := installer.writeUpdateMetadata(); err != nil {
		t.Fatalf("writeUpdateMetadata() error = %v, want graceful git-unavailable skip", err)
	}
	want := "  change  write " + filepath.Join(home, ".local", "share", "pfm", "install", "source-repo") +
		"\n  skip    git unavailable — pre-push gate not armed in " + clone + "\n  change  write " +
		binaryOwnershipPath(home) + "\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q\nwant   %q", stdout.String(), want)
	}
}

// A pre-push hook the gate refuses to arm is a FAIL row of its own: the
// binary-ownership ledger pfm update relies on is still written.
func TestWriteUpdateMetadataWritesTheLedgerPastARefusedGate(t *testing.T) {
	t.Parallel()
	home, clone := t.TempDir(), t.TempDir()
	hook := filepath.Join(clone, ".githooks", "pre-push")
	writeFixture(t, hook, "#!/bin/sh\nexit 0\n")
	var stdout bytes.Buffer
	installer := &engine{options: Options{Home: home, SourceRepo: clone, Stdout: &stdout}, apply: true}
	err := installer.writeUpdateMetadata()
	refusal := hook + " is not an executable regular file — refusing to arm a broken pre-push hook"
	if err == nil || err.Error() != refusal {
		t.Fatalf("writeUpdateMetadata() error = %v, want %q", err, refusal)
	}
	if !strings.Contains(stdout.String(), "  FAIL    "+refusal+"\n") {
		t.Fatalf("stdout = %q, want the FAIL row %q", stdout.String(), refusal)
	}
	if _, statErr := os.Stat(binaryOwnershipPath(home)); statErr != nil {
		t.Fatalf("binary-ownership ledger not written past the refused gate: %v", statErr)
	}
}

// An absent marker, an unusable clone and a marker that cannot be read are three answers, never one.
func TestReadSourceRepoMarkerDistinguishesAbsenceFromAnUnusableClone(t *testing.T) {
	t.Parallel()
	var clone string
	for _, tc := range []struct {
		name string
		seed func(t *testing.T, home string)
		// is must match and isNot must not; a nil is leaves only the two answered states refused.
		is    []error
		isNot []error
		named bool
	}{
		{
			name: "no marker recorded", seed: func(*testing.T, string) {},
			is: []error{paths.ErrNoSourceRepoMarker, os.ErrNotExist}, isNot: []error{paths.ErrSourceRepoUnusable},
		},
		{name: "marker names a vanished clone", seed: func(t *testing.T, home string) {
			clone = filepath.Join(t.TempDir(), "moved-away")
			makeDirs(t, clone)
			must(t, paths.WriteSourceRepoMarker(home, clone))
			must(t, os.Remove(clone))
		}, is: []error{paths.ErrSourceRepoUnusable}, isNot: []error{paths.ErrNoSourceRepoMarker}, named: true},
		{name: "marker holds more than one path", seed: func(t *testing.T, home string) {
			writeFixture(t, paths.SourceRepoPath(home), "/one\n/two\n")
		}, is: []error{paths.ErrSourceRepoUnusable}},
		{name: "marker cannot be read at all", seed: func(t *testing.T, home string) {
			makeDirs(t, paths.SourceRepoPath(home))
		}, isNot: []error{paths.ErrNoSourceRepoMarker, paths.ErrSourceRepoUnusable}},
	} {
		home := t.TempDir()
		tc.seed(t, home)
		_, err := paths.ReadSourceRepoMarker(home)
		if err == nil {
			t.Fatalf("%s: read clean, want an error", tc.name)
		}
		for _, want := range tc.is {
			if !errors.Is(err, want) {
				t.Fatalf("%s: err = %v, want %v", tc.name, err, want)
			}
		}
		for _, refused := range tc.isNot {
			if errors.Is(err, refused) {
				t.Fatalf("%s: err = %v also claims %v", tc.name, err, refused)
			}
		}
		if tc.named && !strings.Contains(err.Error(), clone) {
			t.Fatalf("%s: err = %v, want the recorded path %s named", tc.name, err, clone)
		}
	}
}

// fenceGitOutputRunner answers the pre-push gate's git probes the way a fenced
// linked worktree does: `git -C <repo>` alone cannot resolve the worktree's
// `.git` file (it names a host path the container never mounts), so only a
// call carrying the fence-mounted --git-dir succeeds. An empty gitDir inverts
// it: only a call carrying NO --git-dir succeeds (an unfenced clone). A call
// that does not resolve fails as git does, exit 128 with refusal on stderr.
type fenceGitOutputRunner struct {
	gitDir  string
	refusal string
	unarmed bool // core.hooksPath unset: `config --get` exits 1, a write hits the read-only mount
	calls   []string
}

const (
	brokenGitFileRefusal = "fatal: not a git repository: /host/only/.git/worktrees/flight\n"
	nonRepositoryRefusal = "fatal: not a git repository (or any of the parent directories): .git\n"
)

func (runner *fenceGitOutputRunner) Run(context.Context, string, ...string) error {
	return errors.New("Run not scripted")
}

func (runner *fenceGitOutputRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	runner.calls = append(runner.calls, call)
	resolves := !strings.Contains(call, "--git-dir")
	if runner.gitDir != "" {
		resolves = strings.Contains(call, "--git-dir "+runner.gitDir+" ")
	}
	if !resolves {
		return nil, commandExitError{name: name, code: 128, text: runner.refusal}
	}
	switch {
	case strings.Contains(call, "rev-parse --show-toplevel"):
		return []byte("/worktree\n"), nil
	case strings.Contains(call, "config --local --get core.hooksPath") && runner.unarmed:
		return nil, commandExitError{name: name, code: 1}
	case strings.Contains(call, "config --local --get core.hooksPath"):
		return []byte(".githooks\n"), nil
	case strings.Contains(call, "config core.hooksPath .githooks") && runner.unarmed:
		return nil, commandExitError{
			name: name,
			code: 255,
			text: "error: could not lock config file /pfm-git-common/config: Read-only file system\n",
		}
	}
	return nil, errors.New("unscripted git call: " + call)
}

func armWithRunner(t *testing.T, clone string, runner *fenceGitOutputRunner) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	installer := &engine{
		options: Options{Home: t.TempDir(), SourceRepo: clone, Stdout: &stdout, Runner: runner},
		apply:   true,
	}
	err := installer.armSourceRepoPrePushGate(clone)
	return stdout.String(), err
}

// TestInstallArmsPrePushGateThroughTheFenceGitDir pins how the gate reaches git. Inside the fence, from
// a LINKED worktree, a bare `git -C <repo>` cannot resolve the worktree's .git file (a host path), so the
// gate goes through the mounted git directory, as the store does — but only for the fenced worktree
// itself: any other clone is armed bare, never through another repository's config. A clone git calls
// "not a git repository" (said on stderr) is a named skip, and an unarmed clone inside the fence is a
// named skip with no write, since the fence mounts git read-only and the host install arms it.
func TestInstallArmsPrePushGateThroughTheFenceGitDir(t *testing.T) {
	const fence = "/pfm-git-common/worktrees/flight"
	bare := []string{"git -C {clone} rev-parse --show-toplevel", "git -C {clone} config --local --get core.hooksPath"}
	fenced := []string{
		"git -C {clone} --git-dir " + fence + " --work-tree {clone} rev-parse --show-toplevel",
		"git -C {clone} --git-dir " + fence + " --work-tree {clone} config --local --get core.hooksPath",
	}
	for _, tc := range []struct {
		name, workTree, gitDir string
		runner                 fenceGitOutputRunner
		want                   string
		calls                  []string
	}{
		{
			"fenced worktree", "{clone}", fence,
			fenceGitOutputRunner{gitDir: fence, refusal: brokenGitFileRefusal},
			"  ok      pre-push gate armed core.hooksPath=.githooks in {clone}\n", fenced,
		},
		{
			"another worktree fenced", "{other}", "/pfm-git-common/worktrees/other",
			fenceGitOutputRunner{refusal: brokenGitFileRefusal},
			"  ok      pre-push gate armed core.hooksPath=.githooks in {clone}\n", bare,
		},
		{
			"not a git repository", "", "",
			fenceGitOutputRunner{gitDir: "/never/matched", refusal: nonRepositoryRefusal},
			"  skip    {clone} is not a git repository — pre-push gate not armed\n", bare[:1],
		},
		{
			"unarmed inside the fence", "{clone}", fence,
			fenceGitOutputRunner{gitDir: fence, refusal: brokenGitFileRefusal, unarmed: true},
			"  skip    pre-push gate not armed in {clone} — the fence mounts git read-only; the host install arms it\n",
			fenced,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := buildSourceCloneWithPrePushHook(t)
			fill := strings.NewReplacer("{clone}", clone, "{other}", t.TempDir()).Replace
			t.Setenv("PFM_DEV_REPO_WORK_TREE", fill(tc.workTree))
			t.Setenv("PFM_DEV_REPO_GIT_DIR", tc.gitDir)
			runner := tc.runner
			stdout, err := armWithRunner(t, clone, &runner)
			var want []string
			for _, call := range tc.calls {
				want = append(want, fill(call))
			}
			if err != nil || stdout != fill(tc.want) || !slices.Equal(runner.calls, want) {
				t.Fatalf("armSourceRepoPrePushGate() error = %v\nstdout %q\nwant   %q\ncalls %q\nwant  %q",
					err, stdout, fill(tc.want), runner.calls, want)
			}
		})
	}
}

// TestInstallFailsPrePushGateWhenTheRepositoryCannotBeReached pins the error
// apart from the absence: git also says "not a git repository: <path>" when a
// linked worktree's gitdir is gone, or the fence's mounted git directory is.
// That repository exists and could not be read — install must fail naming it,
// never report "is not a git repository" and carry on unarmed.
func TestInstallFailsPrePushGateWhenTheRepositoryCannotBeReached(t *testing.T) {
	for _, tc := range []struct {
		name, fenceGitDir, refusal string
	}{
		{"broken linked worktree", "", brokenGitFileRefusal},
		{
			"unreadable fence git dir",
			"/pfm-git-common/worktrees/gone",
			"fatal: not a git repository: '/pfm-git-common/worktrees/gone'\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := buildSourceCloneWithPrePushHook(t)
			t.Setenv("PFM_DEV_REPO_WORK_TREE", clone)
			t.Setenv("PFM_DEV_REPO_GIT_DIR", tc.fenceGitDir)
			stdout, err := armWithRunner(t, clone, &fenceGitOutputRunner{gitDir: "/never/matched", refusal: tc.refusal})
			if err == nil || !strings.Contains(err.Error(), "resolve "+clone+" as a git repository") {
				t.Fatalf("armSourceRepoPrePushGate() error = %v (stdout %q), want the repository named", err, stdout)
			}
			if strings.Contains(stdout, "is not a git repository") {
				t.Fatalf("stdout = %q, an unreachable repository reported as absent", stdout)
			}
		})
	}
}

func TestUpdateMetadataResolvesAliasOnce(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	repo := filepath.Join(root, "repo")
	must(t, os.Mkdir(repo, 0o700))
	alias := filepath.Join(root, "alias")
	must(t, os.Symlink(repo, alias))
	writeFixture(t, paths.SourceRepoPath(home), alias+"\n")
	installer := &engine{
		options:     Options{Home: home, Stdout: &bytes.Buffer{}},
		apply:       true,
		stamp:       "test",
		managedRoot: managedRootForHome(home),
	}
	installer.options.SourceRepo = alias
	must(t, installer.writeUpdateMetadata())
	content, err := os.ReadFile(paths.SourceRepoPath(home))
	if err != nil || string(content) != repo+"\n" {
		t.Fatalf("marker=%q err=%v", content, err)
	}
	idle := &engine{
		options:     Options{Home: home, Stdout: &bytes.Buffer{}},
		apply:       true,
		stamp:       "test",
		managedRoot: managedRootForHome(home),
	}
	idle.options.SourceRepo = alias
	must(t, idle.writeUpdateMetadata())
	repos, err := installer.recordedProfessorSourceRepos()
	if err != nil || len(repos) != 1 || repos[0] != repo {
		t.Fatalf("repos=%q err=%v", repos, err)
	}
}

func TestManagedRootUninstallRetirement(t *testing.T) {
	for _, scenario := range []string{"fresh", "root leftover", "asset leftover", "rumdl config"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			managed := managedRootForHome(home)
			var output bytes.Buffer
			options := Options{
				Mode: ModeApply, Home: home, Runner: &fakeRunner{}, Stdout: &output,
				CodexHomes: []string{}, MCPConfigPath: testConfigPath(t), Env: &paths.MapEnv{
					HomeDir: home, Values: map[string]string{enginesync.EnvBin: testjail.EngineSyncBin()},
				},
			}
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatalf("install: %v\n%s", err, output.String())
			}
			var leftover, want string
			switch scenario {
			case "root leftover":
				leftover = filepath.Join(managed, "operator-note.txt")
				writeFixture(t, leftover, "operator note\n")
				want = "  skip    leave non-empty managed root " + managed + ": operator-note.txt\n"
			case "asset leftover":
				leftover = filepath.Join(managed, "bin", "operator-extra")
				writeFixture(t, leftover, "operator note\n")
				want = "  skip    leave non-empty managed directory " + filepath.Dir(leftover) + ": "
			case "rumdl config":
				writeFixture(t, filepath.Join(home, ".config", "rumdl", "rumdl.toml"), rumdlUserConfig)
			}
			output.Reset()
			options.Mode = ModeUninstall
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatalf("uninstall: %v\n%s", err, output.String())
			}
			if leftover != "" {
				if !strings.Contains(output.String(), want) {
					t.Fatalf("output missing %q:\n%s", want, output.String())
				}
				if got := readFixture(t, leftover); got != "operator note\n" {
					t.Fatalf("operator leftover=%q", got)
				}
			} else {
				requireNoPath(t, managed, "uninstall left managed root")
			}
			if scenario == "rumdl config" {
				requireNoPath(t, filepath.Join(home, ".config", "rumdl", "rumdl.toml"), "owned rumdl config remains")
			}
		})
	}
}

func TestMovedCloneInstallRefreshesMarker(t *testing.T) {
	home, clone, _ := aliasInstallFixture(t)
	writeFixture(t, paths.SourceRepoPath(home), filepath.Join(home, "moved-away")+"\n")
	_, markerErr := paths.ReadSourceRepoMarker(home)
	var output bytes.Buffer
	if _, err := Run(context.Background(), Options{
		Mode: ModeApply, Home: home, SourceRepo: clone, Runner: &fakeRunner{}, Stdout: &output,
		CodexHomes: []string{}, MCPConfigPath: testConfigPath(t),
	}); err != nil {
		t.Fatalf("install from moved clone: %v\n%s", err, output.String())
	}
	want := "  skip    registry-ownership check skipped: read source repository marker for registry-ownership check: " +
		markerErr.Error() + " — rerun pfm install --yes from inside your Professor clone\n"
	if !strings.Contains(output.String(), want) {
		t.Errorf("output missing %q:\n%s", want, output.String())
	}
	if got, err := paths.ReadSourceRepoMarker(home); err != nil || got != clone {
		t.Fatalf("refreshed marker=%q err=%v, want %q", got, err, clone)
	}
}
