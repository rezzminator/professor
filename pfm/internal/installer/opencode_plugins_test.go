package installer

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// TestOpenCodePluginsRoundTrip stages the plugins where OpenCode scans its
// config dir, the dir as written even when the config file is a symlink into a
// dotfiles tree, each carrying this home's pfm binary and its own entry, leaves
// current copies alone, and removes them on uninstall; doctor's probe reports
// each MISSING before the install and after the uninstall, STALE when edited,
// and nothing while current.
func TestOpenCodePluginsRoundTrip(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode", "plugins")
	guard, reporter := filepath.Join(dir, "pfm-engine-guard.js"), filepath.Join(dir, "pfm-herdr.js")
	dotfiles := filepath.Join(home, "dotfiles")
	writeFixture(t, filepath.Join(dotfiles, "opencode.jsonc"), "{}")
	if err := os.MkdirAll(filepath.Dir(OpenCodeConfigPath(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "opencode.jsonc"), OpenCodeConfigPath(home)); err != nil {
		t.Fatal(err)
	}
	probe := func(want string) {
		t.Helper()
		var states []string
		for _, row := range probeOpenCodePlugins(home, nil) {
			if filepath.Dir(row.Hook.File) != dir || row.Hook.Target != "opencode" {
				t.Fatalf("probe row %+v, want one naming opencode and a file in %s", row, dir)
			}
			states = append(states, filepath.Base(row.Hook.File)+" "+row.State)
		}
		if got := strings.Join(states, ","); got != want {
			t.Fatalf("probe states=%q, want %q", got, want)
		}
	}
	const missing = "pfm-engine-guard.js missing,pfm-herdr.js missing"
	probe(missing)
	var output bytes.Buffer
	e := &engine{apply: true, options: Options{
		Mode: ModeApply, Home: home, OpenCodeConfigPath: OpenCodeConfigPath(home), Stdout: &output,
	}}
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dotfiles, "plugins")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("plugin staged beside the symlink's target %s: %v", dotfiles, err)
	}
	probe("")
	var raw []byte
	for plugin, wants := range map[string][]string{
		guard: {
			`const ENTRY = ["internal", "engine-guard", "--engine", "opencode"]`,
			`const TOOLS = new Set(["bash", "edit", "write", "apply_patch", "multiedit", "patch"])`,
		},
		reporter: {`const ENTRY = ["internal", "herdr-state", "--engine", "opencode"]`},
	} {
		var err error
		if raw, err = os.ReadFile(plugin); err != nil {
			t.Fatalf("plugin not staged at %s: %v\noutput:\n%s", plugin, err, output.String())
		}
		lines := strings.Split(string(raw), "\n")
		for _, want := range append(wants, `const PFM_BINARY = "`+home+`/.local/bin/pfm"`) {
			if !slices.Contains(lines, want) {
				t.Fatalf("staged plugin %s lacks the line\n%s\ngot:\n%s", plugin, want, raw)
			}
		}
	}
	wantOutput := func(step, verb string) {
		t.Helper()
		if want := verb + guard + "\n" + verb + reporter + "\n"; output.String() != want {
			t.Fatalf("%s output=%q, want %q", step, output.String(), want)
		}
	}
	wantOutput("install", "  change  create ")

	output.Reset()
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	wantOutput("second install", "  ok      ")

	writeFixture(t, reporter, readFixture(t, reporter)+"// edited\n")
	probe("pfm-herdr.js stale")

	output.Reset()
	e.options.Mode = ModeUninstall
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	wantOutput("uninstall", "  change  remove ")
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatalf("uninstall left %v in %s: %v", left, dir, err)
	}
	probe(missing)
}

// TestOpenCodePluginLogDirPluginFollowsTheClaudeSettings: the plugin carrying
// PLUGIN_LOG_DIR into every OpenCode chat is staged only while a Claude
// account's settings.json sets an absolute value, is judged by doctor against
// that value, follows it when it moves, goes when it goes, and stays as it was
// while the settings cannot be read. One home lives through every row in turn;
// the installing process's own PLUGIN_LOG_DIR is one chat's and never staged.
// The value sits in the second account's settings, so every account is read. A
// dry run lists the file apply would create, a --config-dir install keeps it
// and uninstall removes it while the settings still set the folder.
func TestOpenCodePluginLogDirPluginFollowsTheClaudeSettings(t *testing.T) {
	t.Setenv("PLUGIN_LOG_DIR", "/launching-chat")
	home := t.TempDir()
	first := pfmconfig.Account{ID: 1, ConfigDir: filepath.Join(home, ".claude-first")}
	writeFixture(t, filepath.Join(first.ConfigDir, "settings.json"), `{}`)
	account := pfmconfig.Account{ID: 2, ConfigDir: filepath.Join(home, ".claude")}
	accounts := []pfmconfig.Account{first, account}
	settings := filepath.Join(account.ConfigDir, "settings.json")
	plugin := filepath.Join(home, ".config", "opencode", "plugins", "pfm-plugin-log-dir.js")
	const created, rewritten = "  change  create ", "  change  rewrite "
	carrying := func(folder string) string { return `const PLUGIN_LOG_DIR = "` + folder + `"` }
	for _, step := range []struct {
		name, settings, before, output, line, after string
	}{
		{
			"unreadable before any file", `{"env":`, "unreadable",
			"  warn    keep " + plugin + " as it is: parse " + settings + ": unexpected end of JSON input\n",
			"", "unreadable",
		},
		{"no value", `{"env":{"OTHER":"1"}}`, "", "", "", ""},
		{"empty value", `{"env":{"PLUGIN_LOG_DIR":""}}`, "", "", "", ""},
		{
			"configured", `{"env":{"PLUGIN_LOG_DIR":"/logs/one"}}`, "missing",
			created + plugin + "\n", carrying("/logs/one"), "",
		},
		{
			"unchanged", `{"env":{"PLUGIN_LOG_DIR":"/logs/one"}}`, "",
			"  ok      " + plugin + "\n", carrying("/logs/one"), "",
		},
		{
			"moved", `{"env":{"PLUGIN_LOG_DIR":"/logs/a \"b\""}}`, "stale",
			rewritten + plugin + " (backup preserved)\n", carrying(`/logs/a \"b\"`), "",
		},
		{
			"unreadable settings", `{"env":`, "unreadable",
			"  warn    keep " + plugin + " as it is: parse " + settings + ": unexpected end of JSON input\n",
			carrying(`/logs/a \"b\"`), "unreadable",
		},
		{
			"relative value", `{"env":{"PLUGIN_LOG_DIR":"logs"}}`, "unreadable",
			"  warn    keep " + plugin + " as it is: " + settings + `: env.PLUGIN_LOG_DIR "logs" is not absolute` + "\n",
			carrying(`/logs/a \"b\"`), "unreadable",
		},
		{"value gone", `{}`, "stale", "  change  remove " + plugin + "\n", "", ""},
	} {
		writeFixture(t, settings, step.settings)
		probe := func(when, want string) {
			t.Helper()
			var got string
			for _, row := range ProbeExpectedHooks(home, pfmconfig.Config{Accounts: accounts}) {
				if row.Hook.File == plugin {
					got += row.State
				}
			}
			if got != want {
				t.Errorf("%s: doctor's state %s install = %q, want %q", step.name, when, got, want)
			}
		}
		probe("before", step.before)
		var output bytes.Buffer
		e := &engine{apply: true, options: Options{
			Mode: ModeApply, Home: home, OpenCodeConfigPath: OpenCodeConfigPath(home), Stdout: &output,
			ClaudeAccounts: accounts,
		}}
		if err := e.wireOpenCodePlugins(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		var said string
		for _, line := range strings.SplitAfter(output.String(), "\n") {
			if strings.Contains(line, plugin) {
				said += line
			}
		}
		if said != step.output {
			t.Errorf("%s: output = %q, want %q", step.name, said, step.output)
		}
		raw, err := os.ReadFile(plugin)
		switch {
		case step.line == "" && !errors.Is(err, fs.ErrNotExist):
			t.Errorf("%s: %s = %q, %v, want no file", step.name, plugin, raw, err)
		case step.line != "" && !slices.Contains(strings.Split(string(raw), "\n"), step.line):
			t.Errorf("%s: %s lacks the line %s (%v):\n%s", step.name, plugin, step.line, err, raw)
		}
		probe("after", step.after)
	}

	run := func(mode Mode, options Options) string {
		t.Helper()
		var output bytes.Buffer
		options.Mode, options.Home, options.Stdout = mode, home, &output
		options.OpenCodeConfigPath = OpenCodeConfigPath(home)
		e := &engine{apply: mode != ModeDryRun, options: options, managedRoot: filepath.Join(home, "managed")}
		if mode == ModeDryRun {
			if err := e.ensureClaudeEnv(false); err != nil {
				t.Fatalf("plan claude.env: %v\n%s", err, output.String())
			}
			output.Reset()
		}
		if err := e.wireOpenCodePlugins(); err != nil {
			t.Fatal(err)
		}
		var said string
		for _, line := range strings.SplitAfter(output.String(), "\n") {
			if strings.Contains(line, plugin) {
				said += line
			}
		}
		return said
	}
	dry := run(ModeDryRun, Options{ClaudeAccounts: accounts, ClaudePluginsFromCheckout: true})
	if !strings.HasSuffix(dry, "create "+plugin+"\n") {
		t.Errorf("first-install dry run output = %q, want it to list creating %s", dry, plugin)
	}
	writeFixture(t, settings, `{"env":{"PLUGIN_LOG_DIR":"/logs/one"}}`)
	run(ModeApply, Options{ClaudeAccounts: accounts})
	roster := []string{first.ConfigDir, account.ConfigDir}
	if got, want := run(ModeApply, Options{RosterConfigDirs: roster}), "  ok      "+plugin+"\n"; got != want {
		t.Errorf("--config-dir install output = %q, want %q", got, want)
	}
	run(ModeUninstall, Options{ClaudeAccounts: accounts})
	if _, err := os.Stat(plugin); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("uninstall left %s: %v", plugin, err)
	}
}

// TestOpenCodeCrosschatPluginFile: crosschat's plugin is staged as
// crosschat.js, the name OpenCode lists it by; pfm's former file goes on every
// run, and a crosschat.js pfm did not write is kept as it is.
func TestOpenCodeCrosschatPluginFile(t *testing.T) {
	t.Parallel()
	const foreign = "export const Mine = async () => ({})\n"
	for _, row := range []struct {
		name, held string
		mode       Mode
		legacy     bool
		want       string // what crosschat.js holds after: "pfm", "" absent, else itself
	}{
		{name: "install stages it", mode: ModeApply, want: "pfm"},
		{name: "install replaces the former file", mode: ModeApply, legacy: true, want: "pfm"},
		{name: "install keeps a foreign file", held: foreign, mode: ModeApply, want: foreign},
		{name: "uninstall keeps a foreign file", held: foreign, mode: ModeUninstall, legacy: true, want: foreign},
		{name: "uninstall removes pfm's own", held: "export const PfmCrosschat = 1\n", mode: ModeUninstall},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir := filepath.Join(home, ".config", "opencode", "plugins")
			current, former := filepath.Join(dir, "crosschat.js"), filepath.Join(dir, "pfm-crosschat.js")
			if row.held != "" {
				writeFixture(t, current, row.held)
			}
			if row.legacy {
				writeFixture(t, former, "old\n")
			}
			var output bytes.Buffer
			e := &engine{apply: true, options: Options{
				Mode: row.mode, Home: home, OpenCodeConfigPath: OpenCodeConfigPath(home), Stdout: &output,
				ClaudeAccounts: []pfmconfig.Account{{ID: 1, ConfigDir: filepath.Join(home, ".claude")}},
			}}
			if err := e.wireOpenCodePlugins(); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(current)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			got := string(raw)
			if strings.Contains(got, "\nexport const PfmCrosschat = async (input) => {\n") {
				got = "pfm"
			}
			if got != row.want {
				t.Fatalf("%s holds %q, want %q\noutput:\n%s", current, got, row.want, output.String())
			}
			if _, err := os.Stat(former); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("former plugin %s left behind: %v\noutput:\n%s", former, err, output.String())
			}
			kept := "  warn    keep " + current + " as it is: pfm did not write it\n"
			if strings.Contains(output.String(), kept) != (row.held == foreign) {
				t.Fatalf("output lacks or wrongly has %q:\n%s", kept, output.String())
			}
			if row.held == foreign {
				rows := probeOpenCodePlugins(home, []string{filepath.Join(home, ".claude")})
				var states []string
				for _, probed := range rows {
					if probed.Hook.File == current {
						states = append(states, probed.State)
					}
				}
				if got := strings.Join(states, ","); got != "stale" {
					t.Fatalf("probe of a foreign file pfm's plugin belongs at = %q, want stale", got)
				}
				for _, probed := range probeOpenCodePlugins(home, nil) {
					if probed.Hook.File == current {
						t.Fatalf("probe with nothing to stage judges a foreign file: %+v", probed)
					}
				}
			}
		})
	}
}
