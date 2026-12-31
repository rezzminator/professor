package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// handoffHost is a host with one omp home and a Professor clone holding the handoff-compaction plugin.
type handoffHost struct {
	*engine
	t                         *testing.T
	clone, plugin, extensions string
	output                    *bytes.Buffer
	git                       *handoffRunner
}

// handoffRunner is omp's settings, and git as the submodule's checkout.
type handoffRunner struct {
	ompSettingsRunner
	checkout func()
	exit     int
	ran      []string
}

func (runner *handoffRunner) Run(ctx context.Context, argv []string, options deps.RunOptions) (deps.RunResult, error) {
	if argv[0] != "git" {
		return runner.ompSettingsRunner.Run(ctx, argv, options)
	}
	runner.ran = append(runner.ran, strings.Join(argv, " "))
	if runner.exit == 0 {
		runner.checkout()
	}
	return deps.RunResult{ExitCode: runner.exit, Stderr: []byte("could not read from remote\n")}, nil
}

func newHandoffHost(t *testing.T) *handoffHost {
	t.Helper()
	root := t.TempDir()
	home, clone := filepath.Join(root, "agent"), filepath.Join(root, "clone")
	must(t, os.MkdirAll(home, 0o700))
	for _, command := range ompCommands {
		writeFixture(t, filepath.Join(clone, filepath.FromSlash(command.skill())), "---\nname: x\n---\nbody\n")
	}
	host := &handoffHost{
		t: t, clone: clone, extensions: filepath.Join(home, "extensions"), output: &bytes.Buffer{},
		plugin: filepath.Join(clone, "plugins", "handoff-compaction", "plugins", "handoff-compaction"),
	}
	host.git = &handoffRunner{
		ompSettingsRunner: ompSettingsRunner{home: home, values: map[string]any{}},
		checkout:          host.checkOut,
	}
	host.engine = &engine{apply: true, options: Options{
		Mode:          ModeApply,
		Home:          root,
		SourceRepo:    clone,
		OMPHomes:      []string{home},
		ProcessRunner: host.git,
		Stdout:        host.output,
	}}
	return host
}

// checkOut puts the plugin into the clone.
func (host *handoffHost) checkOut() {
	for path, content := range map[string]string{
		".claude-plugin/plugin.json": "{}", "core/items.ts": "// items\n", "omp/index.ts": "// index\n",
		"omp/rows.ts": "// rows\n", "hooks/handoff-compaction.ts": "// Claude Code's\n",
	} {
		writeFixture(host.t, filepath.Join(host.plugin, filepath.FromSlash(path)), content)
	}
}

// run is one install or uninstall, returning what it said.
func (host *handoffHost) run() (string, error) {
	host.output.Reset()
	err := host.wireOMPUI(host.t.Context())
	return host.output.String(), err
}

func (host *handoffHost) install() string {
	host.t.Helper()
	said, err := host.run()
	must(host.t, err)
	return said
}

// ownFolder is a folder of the user's own beside the staged copies.
const ownFolder = "professor-handoff-mine"

// folders are the staged copies in the omp home.
func (host *handoffHost) folders() []string {
	host.t.Helper()
	found, err := filepath.Glob(filepath.Join(host.extensions, "professor-handoff-*"))
	must(host.t, err)
	var folders []string
	for _, path := range found {
		if name := filepath.Base(path); name != ownFolder {
			folders = append(folders, name)
		}
	}
	return folders
}

func (host *handoffHost) loader() string {
	return filepath.Join(host.extensions, "professor-handoff.ts")
}

// loads fails unless the loader names the only copy and that copy is the plugin's part for omp.
func (host *handoffHost) loads() string {
	host.t.Helper()
	folders := host.folders()
	if len(folders) != 1 {
		host.t.Fatalf("staged copies %q, want one", folders)
	}
	loader, entry := readFixture(host.t, host.loader()), `from "./`+folders[0]+`/omp/index.ts";`
	if !strings.Contains(loader, "export * "+entry) || !strings.Contains(loader, "export { default } "+entry) {
		host.t.Fatalf("the loader does not hand on %s:\n%s", folders[0], loader)
	}
	for _, path := range []string{"core/items.ts", "omp/index.ts", "omp/rows.ts"} {
		path = filepath.FromSlash(path)
		if got, want := readFixture(host.t, filepath.Join(host.extensions, folders[0], path)),
			readFixture(host.t, filepath.Join(host.plugin, path)); got != want {
			host.t.Fatalf("staged %s is %q, want %q", path, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(host.extensions, folders[0], "hooks")); err == nil {
		host.t.Fatal("the Claude Code hooks were staged into the omp home")
	}
	return folders[0]
}

func TestOMPHandoffComesFromThePlugin(t *testing.T) {
	t.Parallel()
	host := newHandoffHost(t)
	host.checkOut()
	sizes := filepath.Join(host.extensions, "professor-handoff.json")
	own := filepath.Join(host.extensions, ownFolder, "index.ts")
	writeFixture(t, host.loader(), "// the one-file extension of an older pfm\n")
	writeFixture(t, sizes, "{}")
	writeFixture(t, own, "// the user's\n")

	host.install()
	first := host.loads()
	if said := host.install(); strings.Contains(said, "  change  ") {
		t.Fatalf("a second install changed something:\n%s", said)
	}

	writeFixture(t, filepath.Join(host.extensions, first, "core", "items.ts"), "// cut sho")
	host.install()
	if again := host.loads(); again != first {
		t.Fatalf("a damaged copy moved from %s to %s", first, again)
	}

	writeFixture(t, filepath.Join(host.plugin, "core", "items.ts"), "// ITEMS\n")
	host.install()
	if second := host.loads(); second == first {
		t.Fatalf("a changed plugin kept the folder %s an open chat may still read", first)
	}

	host.options.Mode = ModeUninstall
	host.install()
	if left := host.folders(); len(left) != 0 {
		t.Fatalf("uninstall left %q", left)
	}
	if _, err := os.Stat(host.loader()); err == nil {
		t.Fatal("uninstall left the loader")
	}
	for _, path := range []string{sizes, own} {
		readFixture(t, path)
	}
}

// TestOMPHandoffLoaderComesLast: a copy that could not be written whole is never the one the loader names.
func TestOMPHandoffLoaderComesLast(t *testing.T) {
	t.Parallel()
	host := newHandoffHost(t)
	host.checkOut()
	host.install()
	first := host.loads()
	loader := readFixture(t, host.loader())

	writeFixture(t, filepath.Join(host.plugin, "omp", "rows.ts"), "// rows, reworked\n")
	host.install()
	second := host.loads()

	writeFixture(t, filepath.Join(host.plugin, "omp", "rows.ts"), "// rows\n")
	writeFixture(t, filepath.Join(host.extensions, first), "a file where the folder must go")
	if said, err := host.run(); err == nil {
		t.Fatalf("a copy that cannot be written passed:\n%s", said)
	}
	if got := readFixture(t, host.loader()); got == loader || !strings.Contains(got, second) {
		t.Fatalf("the loader names a copy that is not there:\n%s", got)
	}
	readFixture(t, filepath.Join(host.extensions, second, "omp", "index.ts"))
}

func TestOMPHandoffWithoutThePluginsPart(t *testing.T) {
	t.Parallel()
	const registered = "[submodule]\n\tpath = plugins/handoff-compaction\n"
	for _, test := range []struct {
		name  string
		setUp func(host *handoffHost)
		says  string
		git   int
		loads bool
	}{
		{name: "no plugin", setUp: func(*handoffHost) {}, says: "no checkout at "},
		{name: "a plugin from before omp's part", setUp: func(host *handoffHost) {
			host.checkOut()
			must(host.t, os.RemoveAll(filepath.Join(host.plugin, "omp")))
		}, says: "is older than its part for omp"},
		{name: "a submodule never checked out", setUp: func(host *handoffHost) {
			writeFixture(host.t, filepath.Join(host.clone, ".gitmodules"), registered)
		}, says: "initialise submodule plugins/handoff-compaction", git: 1, loads: true},
		{name: "a submodule that cannot be fetched", setUp: func(host *handoffHost) {
			writeFixture(host.t, filepath.Join(host.clone, ".gitmodules"), registered)
			host.git.exit = 128
		}, says: "could not read from remote", git: 1},
		{name: "a preview", setUp: func(host *handoffHost) {
			writeFixture(host.t, filepath.Join(host.clone, ".gitmodules"), registered)
			host.apply = false
		}, says: "initialise submodule plugins/handoff-compaction"},
	} {
		for _, installed := range []bool{true, false} {
			name := test.name + ", nothing installed"
			if installed {
				name = test.name + ", a copy installed"
			}
			t.Run(name, func(t *testing.T) {
				host := newHandoffHost(t)
				newchat := filepath.Join(host.extensions, "professor-newchat.ts")
				if installed {
					writeFixture(t, host.loader(), "// installed before\n")
					writeFixture(t, newchat, "// its /handoff\n")
				}
				test.setUp(host)
				said := host.install()
				if !strings.Contains(said, test.says) || len(host.git.ran) != test.git {
					t.Fatalf("ran %q, said:\n%s\nwant %q", host.git.ran, said, test.says)
				}
				if test.loads {
					host.loads()
					readFixture(t, newchat)
					return
				}
				if folders := host.folders(); len(folders) != 0 {
					t.Fatalf("staged %q without a source", folders)
				}
				if !installed {
					// /handoff imports the extension, so alone it would fail to load.
					if _, err := os.Stat(newchat); err == nil {
						t.Fatal("/handoff was staged without the extension it imports")
					}
					return
				}
				loader, handoff := readFixture(t, host.loader()), readFixture(t, newchat)
				if loader != "// installed before\n" || handoff != "// its /handoff\n" {
					t.Fatalf("what was installed changed: %q, %q", loader, handoff)
				}
			})
		}
	}
}

// TestOMPHandoffPreview: a preview names what an install would do and does none of it.
func TestOMPHandoffPreview(t *testing.T) {
	t.Parallel()
	host := newHandoffHost(t)
	host.checkOut()
	host.install()
	before := host.loads()
	writeFixture(t, filepath.Join(host.plugin, "omp", "index.ts"), "// index, reworked\n")
	host.apply = false
	said := host.install()
	if strings.Count(said, "professor-handoff") != 3 ||
		!strings.Contains(said, "remove "+filepath.Join(host.extensions, before)) {
		t.Fatalf("a preview did not name the new copy, the loader and the old copy alone:\n%s", said)
	}
	if !slices.Equal(host.folders(), []string{before}) || !strings.Contains(readFixture(t, host.loader()), before) {
		t.Fatalf("a preview changed the home: %q", host.folders())
	}
}
