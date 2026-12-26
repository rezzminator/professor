package installer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestInstallPreviewListsPrunableVersionsAndApplyRemovesOnlyThem is C: the
// prune sibling to wireClaudeLauncher, destructive-defaults-to-preview per
// pfm/CLAUDE.md, and the preview IS the apply's own preview — same
// classification with and without --apply, only the action differs. Four
// versions: the newest two are protected by the keep window, a third is
// protected because a live pid is executing it despite being outside that
// window, and the fourth is the only one either run may remove.
func TestInstallPreviewListsPrunableVersionsAndApplyRemovesOnlyThem(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	makeDirs(t, versions)
	newest := filepath.Join(versions, "2.1.270")
	second := filepath.Join(versions, "2.1.269")
	live := filepath.Join(versions, "2.1.260")
	prunable := filepath.Join(versions, "2.1.250")
	for _, path := range []string{newest, second, live, prunable} {
		must(t, testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\nexit 0\n"), 0o700))
	}

	procRoot := filepath.Join(t.TempDir(), "proc")
	makeDirs(t, filepath.Join(procRoot, "4242"))
	must(t, os.Symlink(live, filepath.Join(procRoot, "4242", "exe")))
	// Candidate scoping (ProbeLiveClaudeVersions) reads argv[0] before ever
	// calling Image, so the fixture needs a cmdline record naming the live
	// build — the same file a real /proc/<pid>/cmdline is.
	writeFixture(t, filepath.Join(procRoot, "4242", "cmdline"), live+"\x00")

	var preview bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeDryRun, Home: home, Runner: &fakeRunner{}, ProcRoot: procRoot, Stdout: &preview,
	}); err != nil {
		t.Fatal(err)
	}
	// Only the actual newest build is labelled "newest"; the second-newest kept
	// build carries a distinct, honest label.
	pruneLines := []string{
		"  change  remove " + prunable + " (2.1.250, 17B)",
		"  ok      keep " + live + " (live (pids 4242))",
		"  ok      keep " + second + " (within keep window)",
		"  ok      keep " + newest + " (newest)",
	}
	wantOutputLines(t, preview.String(), pruneLines, versions+"/")
	for _, path := range []string{newest, second, live, prunable} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("preview removed %s: %v", path, err)
		}
	}

	var apply bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, ProcRoot: procRoot, Stdout: &apply,
	}); err != nil {
		t.Fatal(err)
	}
	wantOutputLines(t, apply.String(), pruneLines, versions+"/")
	if _, err := os.Stat(prunable); !os.IsNotExist(err) {
		t.Fatalf("apply left the prunable version in place: err=%v", err)
	}
	for _, path := range []string{newest, second, live} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("apply removed a protected version %s: %v", path, err)
		}
	}
}

func TestDryRunNeverGatesOnAReachableUserManager(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	runner := &fakeRunner{manager: true, nameSyncActive: true}
	report, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeDryRun, Home: home, Runner: runner,
	})
	if err != nil || report.Changed == 0 {
		t.Fatalf("dry run report=%#v err=%v, want an ungated preview", report, err)
	}
	for _, call := range runner.calls {
		if call == nameSyncStateProbe {
			t.Fatalf("dry run called the running-service gate: %v", runner.calls)
		}
	}
	if entries, readErr := os.ReadDir(home); readErr != nil || len(entries) != 0 {
		t.Fatalf("dry run wrote files: entries=%v err=%v", entries, readErr)
	}
}

func TestDryRunNamesUpdateMetadataWithoutWritingIt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	source := t.TempDir()
	var output bytes.Buffer
	report, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeDryRun, Home: home, SourceRepo: source,
		Stdout: &output, Runner: &fakeRunner{},
	})
	if err != nil || report.Changed == 0 {
		t.Fatalf("dry run report=%#v err=%v\n%s", report, err, output.String())
	}
	for _, path := range []string{paths.SourceRepoPath(home), binaryOwnershipPath(home)} {
		if !strings.Contains(output.String(), "write "+path) {
			t.Errorf("dry run omitted update-metadata path %s:\n%s", path, output.String())
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("dry run wrote update metadata %s: %v", path, err)
		}
	}
}

// TestChangeDescriptionNamesCreateVsBackedUpRewrite is a direct pin on the
// #9 helper: installer.change must report "create" for a target that had
// nothing to back up and "rewrite ... (backup preserved)" only when a
// backup is actually written. Callers pass the SAME existed value that
// gates the backup, so this contract is the whole guarantee.
func TestChangeDescriptionNamesCreateVsBackedUpRewrite(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		existed bool
		want    string
	}{
		{"nothing existed to back up", false, "create /fixture/path"},
		{"a prior file is backed up", true, "rewrite /fixture/path (backup preserved)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := changeDescription("/fixture/path", test.existed); got != test.want {
				t.Fatalf("changeDescription(%q, %v) = %q, want %q", "/fixture/path", test.existed, got, test.want)
			}
		})
	}
}

// TestZshrcCreateOnFreshHomeNamesItselfHonestly: a first install on a home with no .zshrc creates it
// with the shim's source line, says "create" (never a backed-up rewrite) and writes no backup, whether the
// clone comes from the SourceRepo option or the recorded marker.
func TestZshrcCreateOnFreshHomeNamesItselfHonestly(t *testing.T) {
	t.Parallel()
	for _, recorded := range []bool{false, true} {
		home, clone := t.TempDir(), t.TempDir()
		options := Options{MCPConfigPath: testConfigPath(t), Mode: ModeApply, Home: home, Runner: &fakeRunner{}}
		if recorded {
			recordFixtureSourceRepo(t, home, clone)
		} else {
			options.SourceRepo = clone
		}
		var applied bytes.Buffer
		options.Stdout = &applied
		if _, err := Run(context.Background(), options); err != nil {
			t.Fatalf("apply on a fresh home (recorded marker %v): %v\n%s", recorded, err, applied.String())
		}
		zshrc := filepath.Join(home, ".zshrc")
		wantOutputLines(t, applied.String(), []string{"  change  create " + zshrc}, zshrc)
		if matches, _ := filepath.Glob(zshrc + ".pre-professor-*"); len(matches) != 0 {
			t.Fatalf("backup written for a file that did not exist: %v", matches)
		}
		if got, want := readFixture(t, zshrc), shimBlock(clone); got != want {
			t.Fatalf("zshrc = %q\nwant %q", got, want)
		}
	}
}

// fixtureConvergeRetired are the retired lists the converge test seeds a
// leftover of each; the shipped lists are empty.
var fixtureConvergeRetired = retired.Lists{
	HookCommands:  fixtureRetiredHooks.HookCommands,
	HookBinaries:  fixtureRetiredHooks.HookBinaries,
	HookShimHints: fixtureRetiredHooks.HookShimHints,
	Units:         []string{"cc-name-sync.path", "cc-name-sync.timer", "pfm-reminder.service", "pfm-reminder.timer"},
	ConfigFiles:   []retired.ConfigFile{{Path: "bin/cc-kill.sh", Reason: "native pfm command"}},
}

func TestApplyIsSelfContainedIdempotentAndReversible(t *testing.T) {
	t.Parallel()
	for _, kind := range schedulerKinds {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			launchd := kind == servicemanager.KindLaunchd
			host := newInstallHost(t)
			home, clone := host.Home, t.TempDir()
			recordFixtureSourceRepo(t, home, clone)
			config := host.path(".claude")
			codexPath := host.path(".codex", "hooks.json")
			writeFixture(t, codexPath, `{"hooks":{"SubagentStart":[{"matcher":"","hooks":[
      {"type":"command","command":"`+home+`/.local/bin/cc-fleet dream hook codex-subagent-inject"},
      {"type":"command","command":"fixture-codex-keep"}]}]}}`)
			settingsPath := filepath.Join(config, "settings.json")
			writeFixture(t, settingsPath, `{
  "statusLine":{"type":"command","command":"bash ~/.claude/statusline-command.sh"},
  "hooks":{
    "PreToolUse":[{"matcher":"Agent","hooks":[{"type":"command","command":"`+home+`/.local/bin/cc-fleet dream hook agent-inject"}]}],
    "UserPromptSubmit":[
      {"matcher":"","hooks":[{"type":"command","command":"bash ~/.claude/bin/bb-hook.sh"}]},
      {"matcher":"","hooks":[{"type":"command","command":"bash /fixture/cc-usage-hook.sh"}]}
    ]}}`)
			secondarySettings := host.path(".cc", "2", "settings.json")
			writeFixture(t, secondarySettings, `{"hooks":{"UserPromptSubmit":[{"matcher":"","hooks":[`+
				`{"type":"command","command":"pfm chat bb"},{"type":"command","command":"secondary-keep"}]}]}}`)
			writeFixture(t, filepath.Join(config, "bin", "cc-kill.sh"), "retired\n")
			writeFixture(t, host.path(".zshrc"), "alias keep=yes\n")
			unitDir := host.path(".config", "systemd", "user")
			wantedBy := func(target, unit string) string { return filepath.Join(unitDir, target+".target.wants", unit) }
			legacyLinks := []string{
				wantedBy("default", "cc-name-sync.path"),
				wantedBy("timers", "cc-name-sync.timer"),
				wantedBy("timers", "pfm-reminder.timer"),
			}
			renamedUnits := []string{
				filepath.Join(unitDir, "pfm-reminder.service"),
				filepath.Join(unitDir, "pfm-reminder.timer"),
			}
			for _, unit := range renamedUnits {
				writeFixture(t, unit, "[Unit]\nDescription=renamed\n")
			}
			for _, link := range legacyLinks {
				linkFixture(t, filepath.Join("..", filepath.Base(link)), link)
			}
			options := func(options *Options) {
				options.scheduler = schedulerFor(kind)
				options.Now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC) }
				options.retired = &fixtureConvergeRetired
			}
			managed := host.path(".local", "share", "pfm", "install")
			preview, _, err := host.run(ModeDryRun, options)
			if err != nil || preview.Changed == 0 {
				t.Fatalf("dry run report=%#v err=%v", preview, err)
			}
			wantGone(t, filepath.Join(managed, "bin", "claude"))

			report, applied, err := host.run(ModeApply, options)
			if err != nil || report.Changed == 0 {
				t.Fatalf("apply report=%#v err=%v\n%s", report, err, applied)
			}
			// One job, two schedulers: the one this platform installs, none of the other's files.
			agent := host.path("Library", "LaunchAgents", launchdLabel+".plist")
			if launchd {
				info, err := os.Lstat(agent)
				if err != nil {
					t.Fatalf("launch agent was not installed: %v", err)
				}
				// launchd silently ignores a symlinked agent, so this must be a real file.
				if info.Mode()&os.ModeSymlink != 0 {
					t.Fatalf("launch agent is a symlink; launchd will never load it")
				}
				plist := readFixture(t, agent)
				if strings.Contains(plist, "__PFM_HOME__") {
					t.Fatalf("launch agent kept its placeholder:\n%s", plist)
				}
				if !strings.Contains(plist, "<string>"+paths.AgentLauncher(home)+"</string>") ||
					!strings.Contains(plist, home+"/.codex/session_index.jsonl") {
					t.Fatalf("launch agent does not point at this home:\n%s", plist)
				}
				wantGone(t, filepath.Join(managed, "systemd"))
			} else {
				for _, unit := range []string{"pfm-name-sync.service", scheduleServiceUnit, scheduleTimerUnit} {
					assertLink(t, filepath.Join(unitDir, unit), filepath.Join(managed, "systemd", unit))
				}
				assertLink(t, wantedBy("default", "pfm-name-sync.path"), filepath.Join(unitDir, "pfm-name-sync.path"))
				assertLink(t, wantedBy("timers", nameSyncTimerUnit), filepath.Join(unitDir, nameSyncTimerUnit))
				assertLink(t, wantedBy("timers", scheduleTimerUnit), filepath.Join(unitDir, scheduleTimerUnit))
				// The predecessor's enablement links are a systemd concept: a launchd host has none to retire.
				wantGone(t, append(legacyLinks, renamedUnits...)...)
			}
			wantGone(t, filepath.Join(config, "bin", "cc-kill.sh"))
			// F1: host overlays live under the managed root, symlinked at their contracted ~/.local/bin names.
			managedClaude := filepath.Join(managed, "bin", "claude")
			assertLink(t, host.path(".local", "bin", "claude"), managedClaude)
			// The shim's behaviour is pinned in launcher_test.go; install materializes it verbatim.
			wantClaude, err := readAsset("bin/claude")
			must(t, err)
			wantContent(t, managedClaude, string(wantClaude))
			shims := map[string]string{"pfm-statusline": "statusline", "tmux-title-renudge": "tmux-title-renudge"}
			for name, command := range shims {
				managedShim := filepath.Join(managed, "bin", name)
				assertLink(t, host.path(".local", "bin", name), managedShim)
				if info, err := os.Stat(managedShim); err != nil || info.Mode().Perm() != 0o755 {
					t.Fatalf("managed %s mode=%v err=%v, want 0o755", name, info, err)
				}
				wantContent(t, managedShim, "#!/bin/sh\n"+`exec "$HOME/.local/bin/pfm" internal `+command+` "$@"`+"\n")
			}
			if settings := readFixture(t, settingsPath); !strings.Contains(settings, "bb-hook.sh") {
				t.Fatalf("install changed account settings: %s", settings)
			}
			codexHooks := readFixture(t, codexPath)
			if !strings.Contains(codexHooks, "fixture-codex-keep") {
				t.Fatalf("Codex hooks missing %q:\n%s", "fixture-codex-keep", codexHooks)
			}
			// The predecessor command and the paused Dream injection are both gone.
			for _, gone := range []string{"/cc-fleet ", "dream hook codex-subagent-inject"} {
				if strings.Contains(codexHooks, gone) {
					t.Fatalf("Codex hooks retained %q:\n%s", gone, codexHooks)
				}
			}
			if secondary := readFixture(t, secondarySettings); !strings.Contains(secondary, "secondary-keep") {
				t.Fatalf("install changed secondary settings: %s", secondary)
			}
			source := sourceLine(filepath.Join(clone, "pfm", "internal", "installer", "assets", "shim", "pfm.zsh"))
			if zshrc := readFixture(t, host.path(".zshrc")); !strings.Contains(zshrc, source) {
				t.Fatalf("zshrc was not converged:\n%s", zshrc)
			}

			second, output, err := host.run(ModeApply, options)
			if err != nil || second.Changed != 0 {
				t.Fatalf("second apply report=%#v err=%v\n%s", second, err, output)
			}

			host.mustRun(ModeUninstall, options)
			if settings := readFixture(t, settingsPath); strings.Contains(settings, "internal clear-kill") {
				t.Fatalf("uninstall retained clear-kill hook:\n%s", settings)
			}
			codexHooks = readFixture(t, codexPath)
			if !strings.Contains(codexHooks, "fixture-codex-keep") ||
				strings.Contains(codexHooks, "dream hook codex-subagent-inject") {
				t.Fatalf("uninstall did not keep only the operator's Codex hook:\n%s", codexHooks)
			}
			bin := host.path(".local", "bin")
			wantGone(t, managed, filepath.Join(bin, "pfm-statusline"), filepath.Join(bin, "tmux-title-renudge"))
			if launchd {
				wantGone(t, agent)
			}
			wantGone(t,
				wantedBy("default", "pfm-name-sync.path"),
				wantedBy("timers", nameSyncTimerUnit),
				wantedBy("timers", scheduleTimerUnit),
				filepath.Join(unitDir, scheduleServiceUnit),
				filepath.Join(unitDir, scheduleTimerUnit))
		})
	}
}

func TestEmptyCodexRosterSkipsCommandAndAgentMirrors(t *testing.T) {
	host := newInstallHost(t)
	skips := []string{
		"no Codex accounts configured — command mirror has nothing to write",
		"no Codex accounts configured — agent mirror has nothing to write",
	}
	record, engineSync := testjail.FakeEngineSyncRunner(t, `{"ok":true,"events":[{"verb":"skip","message":"`+
		skips[0]+`"},{"verb":"skip","message":"`+skips[1]+`"}],"error":""}`, 0)
	_, output, err := host.run(ModeDryRun, func(options *Options) {
		options.EngineSyncRunner = engineSync
		options.CodexHomes = []string{}
	})
	if err != nil {
		t.Fatalf("zero-Codex preview: %v\n%s", err, output)
	}
	wantOutputLines(t, output, []string{
		"  skip    " + skips[0], "  skip    " + skips[1],
		"  skip    no Codex accounts configured — hooks.json wiring has nothing to wire",
	}, "no Codex accounts")
	wantCalls := []string{"global --home " + host.Home + " --source-repo " + host.path(".professor") +
		" --claude-config-dir " + host.path(".claude") + " --no-codex-home --plan --json"}
	if calls := testjail.EngineSyncCalls(t, record); !slices.Equal(calls, wantCalls) {
		t.Errorf("engine-sync calls = %q\nwant %q", calls, wantCalls)
	}
}

func TestMCPEnablementSurvivesAnUnavailableSystemdUserManagerAndDisableRemovesIt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	wants := filepath.Join(home, ".config", "systemd", "user", "default.target.wants", mcpUnitName)
	options := Options{
		scheduler:     schedulerFor(servicemanager.KindSystemd),
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{},
		MCPEnabled: map[string]bool{"chat": true},
	}
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	assertLink(t, wants, filepath.Join(home, ".config", "systemd", "user", mcpUnitName))

	options.MCPEnabled = map[string]bool{"chat": false}
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	wantGone(t, wants)
}

func TestMCPDisableRemovesEveryStagedSchedulerAsset(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	managed := filepath.Join(home, ".local", "share", "pfm", "install")
	staleLaunchd := filepath.Join(managed, "launchd", "com.professor.pfm.mcp.plist")
	writeFixture(t, staleLaunchd, "stale staged plist\n")
	installer := engine{
		options: Options{
			MCPConfigPath: testConfigPath(t),
			Mode:          ModeApply,
			Home:          home,
			MCPEnabled:    map[string]bool{"chat": false},
			Stdout:        io.Discard,
		},
		apply:       true,
		managedRoot: managed,
	}
	assets, err := assetFiles(nativeScheduler())
	must(t, err)
	if _, err := installer.stageAssets(assets); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staleLaunchd); !os.IsNotExist(err) {
		t.Fatalf("MCP disable retained stale staged launchd plist: %v", err)
	}
}

// An engine-sync conflict on an uninstall is not a preflight refusal: the
// preview skips it, every unwire step runs (the global commands pfm linked go),
// engine-sync's own apply still refuses to write past the conflict, and the run
// exits non-zero naming it.
func TestUninstallCodexConflictFailsTheRunAfterEveryUnwireStep(t *testing.T) {
	home := t.TempDir()
	_, install := testjail.FakeEngineSyncRunner(t, `{"ok":true,"events":[],"error":""}`, 0)
	options := Options{MCPConfigPath: testConfigPath(t), Mode: ModeApply, Home: home, Runner: &fakeRunner{}}
	options.EngineSyncRunner = install
	writeFixture(
		t,
		filepath.Join(home, ".professor", "templates", "global", "commands", "audit-fixture.md"),
		"# audit\n",
	)
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(home, ".claude", "commands", "audit-fixture.md")
	if _, err := os.Lstat(command); err != nil {
		t.Fatalf("install did not wire command fixture: %v", err)
	}
	conflict := "CONFLICT " + filepath.Join(home, ".codex", "prompts", "audit-fixture.md")
	record, engineSync := testjail.FakeEngineSyncRunner(
		t,
		`{"ok":false,"events":[{"verb":"conflict","message":"`+conflict+`"}],"error":""}`,
		1,
	)

	options.Mode = ModeUninstall
	options.EngineSyncRunner = engineSync
	_, err := Run(context.Background(), options)
	if err == nil || !strings.Contains(err.Error(), conflict) || strings.Contains(err.Error(), "preflight") {
		t.Fatalf("uninstall error=%v, want the engine-sync conflict and no preflight refusal", err)
	}
	wantGone(t, command)
	calls := testjail.EngineSyncCalls(t, record)
	if len(calls) != 2 || !strings.Contains(calls[0], " --plan") || strings.Contains(calls[1], " --plan") {
		t.Fatalf("engine-sync calls = %q, want the preview --plan, then the apply", calls)
	}
}

// TestWireGlobalCommandsLinksFilesAndDirectories covers both shapes bullet 2
// of the global-commands behavior spec names: a file entry links as a single
// file symlink, a directory entry (tools/) links as ONE whole-directory
// symlink — never a copy of its contents.
func TestWireGlobalCommandsLinksFilesAndDirectories(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	source := filepath.Join(home, ".professor", "templates", "global", "commands")
	writeFixture(t, filepath.Join(source, "git.md"), "# git command\n")
	writeFixture(t, filepath.Join(source, "tools", "refine.md"), "# tools refine\n")

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{},
	}); err != nil {
		t.Fatal(err)
	}

	assertLink(t, filepath.Join(home, ".claude", "commands", "git.md"), filepath.Join(source, "git.md"))
	assertLink(t, filepath.Join(home, ".claude", "commands", "tools"), filepath.Join(source, "tools"))
}

func TestFutureCommandSourceIncludesTemplateGlobalCommands(t *testing.T) {
	for _, test := range []struct {
		entry    string
		conflict bool
	}{
		{"newcmd.md", false},
		{filepath.Join("newtools", "newcmd.md"), false},
		{"newcmd.md", true},
	} {
		name := test.entry
		if test.conflict {
			name += " conflict"
		}
		t.Run(name, func(t *testing.T) {
			entry := test.entry
			home := t.TempDir()
			source := filepath.Join(home, ".professor", "templates", "global", "commands")
			content := "# new clone command\n"
			writeFixture(t, filepath.Join(source, entry), content)
			registry := filepath.Join(home, ".claude", "commands")
			writeFixture(t, filepath.Join(registry, "local.md"), "# retained local command\n")
			// A command the retired lists' configFiles retire is gone before
			// engine-sync applies, so the preview never stages it.
			symlinkFixture(t, filepath.Join(home, "old-reload.md"), filepath.Join(registry, "reload.md"))
			writeFixture(t, filepath.Join(home, "old-reload.md"), "# old reload\n")
			if test.conflict {
				content = "# local conflict must win\n"
				external := filepath.Join(home, "custom-command.md")
				writeFixture(t, external, content)
				must(t, os.Symlink(external, filepath.Join(registry, entry)))
			}
			installer := &engine{options: Options{
				Home:      home,
				ConfigDir: filepath.Join(home, ".claude"),
				retired: &retired.Lists{
					ConfigFiles: []retired.ConfigFile{{Path: "commands/reload.md", Reason: "retired"}},
				},
			}}
			staged, cleanup, err := installer.futureCommandSource()
			if err != nil {
				t.Fatalf("futureCommandSource: %v", err)
			}
			t.Cleanup(func() {
				if err := cleanup(); err != nil {
					t.Errorf("cleanup command plan: %v", err)
				}
			})
			path := filepath.Join(staged, ".claude", "commands", entry)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != content {
				t.Fatalf("staged clone command %s = %q, %v; want %q", entry, got, err, content)
			}
			if got := readFixture(
				t,
				filepath.Join(staged, ".claude", "commands", "local.md"),
			); got != "# retained local command\n" {
				t.Fatalf("staged local command = %q", got)
			}
			retiredPath := filepath.Join(staged, ".claude", "commands", "reload.md")
			wantGone(t, retiredPath)
		})
	}
}

// TestWireGlobalCommandsSkipsAnAbsentOrEmptySource pins the spec's explicit
// carve-out: a parallel lane may not have populated templates/global/commands
// yet, and that is a reported skip (0 entries), never an error.
func TestWireGlobalCommandsSkipsAnAbsentOrEmptySource(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"absent", "empty"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if name == "empty" {
				must(t, os.MkdirAll(filepath.Join(home, ".professor", "templates", "global", "commands"), 0o700))
			}
			var output bytes.Buffer
			if _, err := Run(context.Background(), Options{
				MCPConfigPath: testConfigPath(t),
				Mode:          ModeApply, Home: home, Stdout: &output, Runner: &fakeRunner{},
			}); err != nil {
				t.Fatalf("apply: %v\n%s", err, output.String())
			}
			if !strings.Contains(output.String(), "(0 entries)") {
				t.Fatalf("%s global commands source was not reported as 0 entries:\n%s", name, output.String())
			}
			entries, err := os.ReadDir(filepath.Join(home, ".claude", "commands"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, entry := range entries {
				t.Fatalf("%s global commands source still wrote %s", name, entry.Name())
			}
		})
	}
}

// TestWireGlobalSkillsLinksTemplateSkillDirectories pins the second half of
// the skills registry: every directory shipped under templates/global/skills/
// becomes ONE whole-directory link in {Home}/.claude/skills, while the
// sources.json registry beside them — a file, not a skill — is never linked.
func TestWireGlobalSkillsLinksTemplateSkillDirectories(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	source := filepath.Join(home, ".professor", "templates", "global", "skills")
	writeFixture(t, filepath.Join(source, "sources.json"), "{}\n")
	writeFixture(t, filepath.Join(source, "architecture-design", "SKILL.md"), "# architecture-design skill\n")

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{},
	}); err != nil {
		t.Fatal(err)
	}

	assertLink(t,
		filepath.Join(home, ".claude", "skills", "architecture-design"),
		filepath.Join(source, "architecture-design"))
	wantGone(t, filepath.Join(home, ".claude", "skills", "sources.json"))
}

// TestWireGlobalSkillsReportsATemplateSkillWithoutSKILLMd pins that the
// SKILL-SOURCE-MISSING report covers template skills too: a directory with no
// SKILL.md is named and left unlinked rather than linked as a loadable skill.
func TestWireGlobalSkillsReportsATemplateSkillWithoutSKILLMd(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	source := filepath.Join(home, ".professor", "templates", "global", "skills")
	makeDirs(t, filepath.Join(source, "half-built"))
	var output bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Stdout: &output, Runner: &fakeRunner{},
	}); err != nil {
		t.Fatalf("apply: %v\n%s", err, output.String())
	}
	wantOutputLines(t, output.String(), []string{
		"  skip    SKILL-SOURCE-MISSING half-built (" + source + "/half-built/SKILL.md absent)",
	}, "half-built")
	wantGone(t, filepath.Join(home, ".claude", "skills", "half-built"))
}

func TestRetireRenamedGlobalAgentsDeletesOnlyTheInstallersOwnFrrLeftover(t *testing.T) {
	t.Parallel()
	const prose = "just prose, no frontmatter\n"
	const own = "---\nname: my-own-frr\ndescription: unrelated agent I happen to have named frr\n---\nbody\n"
	for _, test := range []struct {
		name, content string // content "" plants nothing
		dangling      bool
		keeps         bool
	}{
		{name: "a symlink at the retired path retires unconditionally, even dangling", dangling: true},
		{
			name:    "a regular file whose frontmatter name is frr retires",
			content: "---\nname: frr\ndescription: pre-rename research agent\n---\nbody\n",
		},
		{name: "a same-named user-authored agent with different frontmatter survives", content: own, keeps: true},
		{name: "a regular file with no frontmatter at all survives", content: prose, keeps: true},
		{name: "absent frr.md is a silent no-op"},
	} {
		t.Run(test.name, func(t *testing.T) {
			host := newInstallHost(t)
			frr := host.path(".claude", "agents", "frr.md")
			if test.dangling {
				linkFixture(t, host.path(".professor", "templates", "global", "agents", "frr.md"), frr)
			}
			if test.content != "" {
				writeFixture(t, frr, test.content)
			}
			host.mustRun(ModeApply, func(o *Options) { o.retired = &retired.Lists{GlobalAgents: []string{"frr"}} })
			if test.keeps {
				wantContent(t, frr, test.content)
				return
			}
			wantGone(t, frr)
		})
	}
}

// The source repo is an explicit --source-repo (over a same-named fixture at the {Home}/.professor default), then
// the marker that install recorded: a later install without --source-repo never resets to the default.
func TestGlobalSourceRepoRootPrefersExplicitThenRecordedMarker(t *testing.T) {
	t.Parallel()
	host, elsewhere := newInstallHost(t), t.TempDir()
	skill := filepath.Join("templates", "global", "skills", "pcm")
	writeFixture(t, filepath.Join(elsewhere, skill, "SKILL.md"), "# pcm skill\n")
	writeFixture(t, host.path(".professor", skill, "SKILL.md"), "# wrong pcm skill\n")
	link := host.path(".claude", "skills", "pcm")

	host.mustRun(ModeApply, func(o *Options) { o.SourceRepo = elsewhere })
	assertLink(t, link, filepath.Join(elsewhere, skill))

	must(t, os.RemoveAll(link))
	host.mustRun(ModeApply)
	assertLink(t, link, filepath.Join(elsewhere, skill))
}

// An engine-sync global conflict is a dry run's error and refuses the apply
// in its preflight, before pfm writes anything; the apply itself never runs.

// An engine-sync global conflict is a dry run's error and refuses the apply
// in its preflight, before pfm writes anything; the apply itself never runs.
func TestEngineSyncGlobalConflictRefusesTheApplyBeforeAnyWrite(t *testing.T) {
	home := t.TempDir()
	conflict := "CONFLICT " + filepath.Join(home, ".codex", "prompts", "reload.md")
	record, engineSync := testjail.FakeEngineSyncRunner(
		t,
		`{"ok":false,"events":[{"verb":"conflict","message":"`+conflict+`"}],"error":""}`,
		1,
	)

	var output bytes.Buffer
	_, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t), EngineSyncRunner: engineSync,
		Mode: ModeDryRun, Home: home, Stdout: &output, Runner: &fakeRunner{},
	})
	if err == nil || err.Error() != "engine-sync global: "+conflict {
		t.Fatalf("dry-run error=%v, want the engine-sync conflict; output:\n%s", err, output.String())
	}
	wantOutputLines(t, output.String(), []string{"  conflict " + conflict}, "CONFLICT")

	output.Reset()
	_, err = Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t), EngineSyncRunner: engineSync,
		Mode: ModeApply, Home: home, Stdout: &output, Runner: &fakeRunner{},
	})
	if err == nil || err.Error() != "preflight apply plan: engine-sync global: "+conflict {
		t.Fatalf("apply error=%v, want the pre-mutation conflict refusal; output:\n%s", err, output.String())
	}
	for _, path := range []string{
		filepath.Join(home, ".local", "share", "pfm", "install"),
		filepath.Join(home, ".claude", "agents"),
		binaryOwnershipPath(home),
	} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Errorf("apply preflight wrote %s before refusing the conflict: %v", path, statErr)
		}
	}
	// Both runs only planned: the plan's scratch source home is a fresh temp directory each run.
	plan := regexp.MustCompile(` --source-home \S+`)
	var calls []string
	for _, call := range testjail.EngineSyncCalls(t, record) {
		calls = append(calls, plan.ReplaceAllString(call, " --source-home PLAN"))
	}
	planCall := "global --home " + home + " --source-repo " + home + "/.professor --claude-config-dir " + home +
		"/.claude --codex-home " + home + "/.codex --source-home PLAN --plan --json"
	if want := []string{planCall, planCall}; !slices.Equal(calls, want) {
		t.Fatalf("engine-sync calls = %q\nwant %q", calls, want)
	}
}

// TestEarlyFleetCallsNamesWhatRunsBeforeTheLaunchersExist fixtures the class the
// installer cannot let pass silently: a fleet command CALLED above the source
// line. `cc` is also the POSIX C compiler and `cx` is a name anything may claim,
// so instead of "command not found" the shell runs a stranger — which is how a
// terminal profile calling `cc` from ~/.zshrc greeted every new terminal with
// "clang: error: no input files" while the fleet loaded fine a few lines later.
func TestEarlyFleetCallsNamesWhatRunsBeforeTheLaunchersExist(t *testing.T) {
	t.Parallel()
	const sourced = `[[ -r "/opt/fixture/pfm/install/shim/pfm.zsh" ]] && source "/opt/fixture/pfm/install/shim/pfm.zsh"`

	cases := []struct {
		name    string
		content string
		want    []string
	}{{
		name:    "the canonical bug: a profile hook above the source line",
		content: "export EDITOR=vim\n[[ -n \"$VSCODE_AUTO_CC\" ]] && cc\n" + sourced + "\n",
		want:    []string{"line 2: [[ -n \"$VSCODE_AUTO_CC\" ]] && cc"},
	}, {
		name:    "the same call below the source line is fine",
		content: sourced + "\n[[ -n \"$VSCODE_AUTO_CC\" ]] && cc\n",
		want:    nil,
	}, {
		name:    "no source line yet — the whole file is above the bottom",
		content: "cc-ls\n",
		want:    []string{"line 1: cc-ls"},
	}, {
		name:    "a commented-out call is not a call",
		content: "# cc-ls here would break\ncc  # but this one is real\n" + sourced + "\n",
		want:    []string{"line 2: cc  # but this one is real"},
	}, {
		name:    "definitions and paths are not calls",
		content: "alias cc='echo no'\nexport CCDIR=$HOME/.cc/2\nPATH=$PATH:/opt/cc\n" + sourced + "\n",
		want:    nil,
	}, {
		name: "every launcher, after every separator that starts a command",
		content: "cc1\nfoo; cc2\nfoo && cx\nfoo || cc-ls\n(cc-open)\n" +
			"cc-swap 1\n" + sourced + "\n",
		want: []string{
			"line 1: cc1", "line 2: foo; cc2", "line 3: foo && cx", "line 4: foo || cc-ls",
			"line 5: (cc-open)", "line 6: cc-swap 1",
		},
	}, {
		name:    "an empty rc file reports nothing",
		content: "",
		want:    nil,
	}}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := earlyFleetCalls(testCase.content)
			if len(got) != len(testCase.want) {
				t.Fatalf("earlyFleetCalls() = %q, want %q", got, testCase.want)
			}
			for index, wanted := range testCase.want {
				if got[index] != wanted {
					t.Fatalf("earlyFleetCalls()[%d] = %q, want %q", index, got[index], wanted)
				}
			}
		})
	}
}

// A recorded clone's shim is sourced where the legacy line stood; with no recorded clone the {Home}/.professor
// shim serves when it exists, and otherwise the rc file is left alone and the skip says why.
func TestShimSourceFollowsTheRecordedCloneThenTheFallback(t *testing.T) {
	for _, scenario := range []string{"recorded clone", "fallback exists", "fallback absent", "marker unusable"} {
		t.Run(scenario, func(t *testing.T) {
			home, clone := t.TempDir(), t.TempDir()
			zshrc := filepath.Join(home, ".zshrc")
			writeFixture(t, zshrc, "untouched\n")
			shim := filepath.Join(home, ".professor", "pfm", "internal", "installer", "assets", "shim", "pfm.zsh")
			var want, wantOutput string
			switch scenario {
			case "recorded clone":
				must(t, paths.WriteSourceRepoMarker(home, clone))
				legacy := sourceLine(filepath.Join(home, ".local", "share", "pfm", "install", "shim", "pfm.zsh"))
				writeFixture(t, zshrc, "before\n"+legacy+"\nafter\n")
				want = "before\n" + shimBlock(clone) + "after\n"
			case "fallback exists":
				writeFixture(t, shim, "fixture shim\n")
			case "fallback absent":
				want = "untouched\n"
				wantOutput = "  skip    zshrc: no source repo recorded and " + shim + " does not exist\n"
			case "marker unusable":
				writeFixture(t, paths.SourceRepoPath(home), filepath.Join(home, "moved-away")+"\n")
				_, markerErr := paths.ReadSourceRepoMarker(home)
				want = "untouched\n"
				wantOutput = "  skip    zshrc: " + markerErr.Error() +
					" — rerun pfm install --yes from inside your Professor clone\n"
			}
			var output bytes.Buffer
			installer := &engine{
				options: Options{Home: home, Mode: ModeApply, Stdout: &output},
				apply:   true, stamp: "test", managedRoot: managedRootForHome(home),
			}
			must(t, installer.wireShell(false))
			got := readFixture(t, zshrc)
			if scenario == "fallback exists" {
				if !strings.Contains(got, sourceLine(shim)) {
					t.Fatalf("zshrc=%q, want source line %q", got, sourceLine(shim))
				}
				return
			}
			if got != want || (wantOutput != "" && output.String() != wantOutput) {
				t.Fatalf("zshrc=%q output=%q, want %q and %q", got, output.String(), want, wantOutput)
			}
		})
	}
}

func TestShimUnwireRemovesLegacyAndCloneLinesWithoutMarker(t *testing.T) {
	for _, source := range []string{
		"/fixture/home/.local/share/pfm/install/shim/pfm.zsh",
		"/fixture/clone/pfm/internal/installer/assets/shim/pfm.zsh",
	} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			writeFixture(t, paths.SourceRepoPath(home), filepath.Join(home, "missing-clone")+"\n")
			zshrc := filepath.Join(home, ".zshrc")
			writeFixture(t, zshrc, "export EDITOR=vim\n"+sourceLine(source)+"\n")
			installer := &engine{options: Options{Home: home, Stdout: io.Discard}, apply: true, stamp: "test"}
			must(t, installer.wireShell(true))
			wantContent(t, zshrc, "export EDITOR=vim\n")
		})
	}
}

// The rewriter and the early-call scan must never disagree about where the source line is: one decides where the
// launchers start existing, the other reports what runs before they do.
func TestEarlyCallScanStopsWhereTheRewriterFindsTheSourceLine(t *testing.T) {
	t.Parallel()
	host, clone := newInstallHost(t), t.TempDir()
	recordFixtureSourceRepo(t, host.Home, clone)
	zshrc := host.path(".zshrc")
	writeFixture(t, zshrc, "cc\nsource /old/pfm.zsh\ncc-ls\n")

	output := host.mustRun(ModeApply)
	// Line 1 runs before the launchers exist; line 3 does not.
	wantOutputLines(t, output, []string{
		"  skip    a fleet command runs ABOVE the source line, where it does not exist yet:",
		"          line 1: cc",
	}, "ABOVE the source line", "line 1:", "line 3:")
	// It reports; it never rewrites a line of the operator's shell that is not ours.
	wantContent(t, zshrc, "cc\n"+shimBlock(clone)+"cc-ls\n")
}

// outputRunner is a fakeRunner that can also answer a probe, which is what the
// launch-agent gate needs: launchctl reports a job's state in its output and
// exits zero either way.
type outputRunner struct {
	fakeRunner
	printOutput string
	printErr    error
}

func (runner *outputRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "systemctl" {
		return runner.fakeRunner.Output(ctx, name, args...)
	}
	runner.calls = append(runner.calls, name+" "+strings.Join(args, " "))
	if runner.printErr != nil {
		return nil, runner.printErr
	}
	return []byte(runner.printOutput), nil
}

// TestLaunchAgentGateRefusesOnlyMidExecution pins the macOS half of the rc 97
// refusal. It is deliberately NOT the dead-bus gate: launchd is always live for
// a logged-in user, so the only window worth refusing is an apply that would
// rewrite the agent and its binary while that agent is running.
func TestLaunchAgentGateRefusesOnlyMidExecution(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		output     string
		outputErr  error
		wantRefuse bool
	}{
		{name: "mid-execution refuses", output: "\tstate = running\n", wantRefuse: true},
		// "not running" CONTAINS "running": a substring match here would refuse
		// every install on a perfectly idle agent.
		{name: "idle proceeds", output: "\tstate = not running\n"},
		{name: "unknown label proceeds", outputErr: errors.New("could not find service")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			runner := &outputRunner{printOutput: testCase.output, printErr: testCase.outputErr}
			_, err := Run(context.Background(), Options{
				scheduler:     schedulerFor(servicemanager.KindLaunchd),
				MCPConfigPath: testConfigPath(t),
				Mode:          ModeApply, Home: t.TempDir(), Stdout: io.Discard, Runner: runner,
			})
			if testCase.wantRefuse {
				if !errors.Is(err, ErrLaunchAgentRunning) {
					t.Fatalf("Run() error = %v, want ErrLaunchAgentRunning", err)
				}
				return
			}
			if errors.Is(err, ErrLaunchAgentRunning) {
				t.Fatalf("Run() refused an agent that was not mid-execution: %v", err)
			}
		})
	}
}

// A runner that cannot be probed must not be read as "safe": the installer says
// the gate did not run rather than implying it passed.
func TestLaunchAgentGateAnnouncesWhenItCannotProbe(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	if _, err := Run(context.Background(), Options{
		scheduler:     schedulerFor(servicemanager.KindLaunchd),
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: t.TempDir(), Stdout: &output, Runner: &fakeRunner{},
	}); err != nil {
		t.Fatal(err)
	}
	wantOutputLines(t, output.String(), []string{"  skip    launch-agent gate NOT probed (launchctl print could not " +
		"run or its output could not be read); an apply during a name-sync or schedule run is not refused"}, "launch-agent gate")
}

// shimBlock is the block an install writes into .zshrc to source the clone's shim.
func shimBlock(clone string) string {
	return "# The shell launchers delegate to the pfm engine.\n" +
		sourceLine(filepath.Join(clone, "pfm", "internal", "installer", "assets", "shim", "pfm.zsh")) + "\n"
}

func TestInstallerChangeWritesAndReports(t *testing.T) {
	failure := errors.New("write failed")
	for _, test := range []struct {
		name  string
		apply bool
		err   error
	}{
		{name: "apply", apply: true},
		{name: "action error", apply: true, err: failure},
		{name: "preview"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "asset")
			writeFixture(t, path, "original\n")
			var output bytes.Buffer
			installer := &engine{options: Options{Stdout: &output}, apply: test.apply}
			err := installer.change("write "+path, func() error {
				if err := os.WriteFile(path, []byte("installed\n"), 0o600); err != nil {
					return err
				}
				return test.err
			})
			if !errors.Is(err, test.err) {
				t.Fatalf("change error=%v, want %v", err, test.err)
			}
			if got, want := output.String(), "  change  write "+path+"\n"; got != want {
				t.Fatalf("output=%q, want %q", got, want)
			}
			want := "original\n"
			if test.apply {
				want = "installed\n"
			}
			if got := readFixture(t, path); got != want {
				t.Fatalf("asset=%q, want %q", got, want)
			}
			if installer.report.Changed != 1 {
				t.Fatalf("changed=%d, want one change", installer.report.Changed)
			}
		})
	}
}

func TestEnsureLinkRefusesUnpublishedManagedAsset(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(managedRootForHome(home), "example.command.md")
	target := filepath.Join(home, "commands", "example.md")
	symlinkFixture(t, "old-owned-source", target)
	e := &engine{
		apply:       true,
		managedRoot: managedRootForHome(home),
		options:     Options{Home: home, Stdout: &bytes.Buffer{}},
	}
	if _, err := e.ensureLink(source, target); err == nil {
		t.Fatal("registry linked an unpublished managed asset")
	}
	assertLink(t, target, filepath.Join(filepath.Dir(target), "old-owned-source"))
}

func stageVSCodeExtensionFixture(t *testing.T, managedRoot string) {
	t.Helper()
	for _, name := range []string{"package.json", "extension.js"} {
		asset := vscodeExtensionSource + "/" + name
		content, err := readAsset(asset)
		must(t, err)
		writeFixture(t, filepath.Join(managedRoot, filepath.FromSlash(asset)), string(content))
	}
}

// TestCopyCommandPlanTreeSkipsAnInterruptedLinkStage pins that the directory a
// crash mid-swap leaves under a link-stage name never reaches the Codex
// command preview as a command.
func TestCopyCommandPlanTreeSkipsAnInterruptedLinkStage(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	source := filepath.Join(root, "commands")
	writeFixture(t, filepath.Join(source, "keep.md"), "# keep\n")
	writeFixture(t, filepath.Join(source, atomicfile.LinkStagePrefix+"abc", "stale.md"), "# stale\n")
	target := filepath.Join(root, "preview")
	must(t, copyCommandPlanTree(source, target))
	entries, err := os.ReadDir(target)
	must(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, ",") != "keep.md" {
		t.Fatalf("preview entries = %v, want only keep.md", names)
	}
}

// A host still holding units the retired lists name: uninstall disables and
// unlinks each, as the install that retires them does.
func TestLinuxUninstallRetiresTheRenamedReminderUnits(t *testing.T) {
	home := t.TempDir()
	_, engineSync := testjail.FakeEngineSyncRunner(t, `{"ok":true,"events":[],"error":""}`, 0)
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	units := []string{
		filepath.Join(unitDir, "pfm-reminder.service"),
		filepath.Join(unitDir, "pfm-reminder.timer"),
	}
	for _, unit := range units {
		writeFixture(t, unit, "[Unit]\nDescription=renamed\n")
	}
	runner := &fakeRunner{manager: true, nameSyncIdle: true}
	var removed bytes.Buffer
	if _, err := Run(context.Background(), Options{
		scheduler: schedulerFor(servicemanager.KindSystemd), EngineSyncRunner: engineSync,
		MCPConfigPath: testConfigPath(t), Mode: ModeUninstall, Home: home, Stdout: &removed, Runner: runner,
		retired: &retired.Lists{Units: []string{"pfm-reminder.service", "pfm-reminder.timer"}},
	}); err != nil {
		t.Fatalf("uninstall: %v\n%s", err, removed.String())
	}
	for _, unit := range units {
		wantGone(t, unit)
		if !strings.Contains(strings.Join(runner.calls, "\n"), "systemctl --user disable --now "+filepath.Base(unit)) {
			t.Errorf("uninstall never disabled %s:\n%s", filepath.Base(unit), strings.Join(runner.calls, "\n"))
		}
	}
}

// TestInstallSummaryCountsFailures: the summary line names how many FAIL lines
// the run printed, and reads as before when none did.
func TestInstallSummaryCountsFailures(t *testing.T) {
	for _, test := range []struct {
		report Report
		want   string
	}{
		{Report{Changed: 1, OK: 2, Skipped: 3}, "summary changed=1 ok=2 skipped=3"},
		{Report{Changed: 0, OK: 5, Skipped: 1, Failed: 2}, "summary changed=0 ok=5 skipped=1 failed=2 (each FAIL line above)"},
	} {
		if got := test.report.summary(); got != test.want {
			t.Fatalf("summary = %q, want %q", got, test.want)
		}
	}
	var out bytes.Buffer
	inst := &engine{options: Options{Stdout: &out}}
	_ = inst.fail(errors.New("boom"))
	if inst.report.Failed != 1 || out.String() != "  FAIL    boom\n" {
		t.Fatalf("failed=%d out=%q, want 1 and the FAIL line", inst.report.Failed, out.String())
	}
}
