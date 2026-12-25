package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/agentrole"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestSpawnAuditRegistryPayload(t *testing.T) {
	home := t.TempDir()
	prompt := filepath.Join(home, "p.md")
	if err := os.WriteFile(prompt, []byte("prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{config.SystemPromptProfessor, config.SystemPromptLean, config.SystemPromptProduction} {
		t.Run(policy, func(t *testing.T) {
			machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: policy}}
			launch, err := claudelaunch.Render(
				claudelaunch.Request{Home: home, PromptFile: prompt, Resume: "abc"},
				machine,
			)
			if err != nil {
				t.Fatal(err)
			}
			observation := spawnObservation{Argv: append([]string{launch.Binary}, launch.Argv...), StartedUnix: 200}
			parsed, err := claudelaunch.Parse(observation.Argv)
			if err != nil {
				t.Fatal(err)
			}
			verdict, reason := classifySpawn(parsed, observation, machine.EffectiveClaude(1), home, 100, nil)
			if verdict != spawnInjected {
				t.Fatalf("%s: %s", verdict, reason)
			}
		})
	}
}

func TestSpawnAuditHookDrift(t *testing.T) {
	home := t.TempDir()
	machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}}
	launch, err := claudelaunch.Render(claudelaunch.Request{Home: home}, machine)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := claudelaunch.Parse(append([]string{launch.Binary}, launch.Argv...))
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[int64]string{
		50:  "registry hooks missing (born 50s before the current spawn door)",
		200: "registry hooks missing — some spawn site bypassed the door",
	}
	// A project's or caller's own hook runs after the registry's: no drift.
	added := parsed
	added.Hooks = append(append([]claudelaunch.Hook(nil), parsed.Hooks...),
		claudelaunch.Hook{Event: "Stop", Command: "project-stop"})
	if verdict, reason := classifySpawn(
		added,
		spawnObservation{StartedUnix: 200},
		machine.EffectiveClaude(1),
		home,
		100,
		nil,
	); verdict != spawnInjected {
		t.Errorf("an added hook: %s: %s, want %s", verdict, reason, spawnInjected)
	}
	for name, change := range map[string]func([]claudelaunch.Hook) []claudelaunch.Hook{
		"missing": func(hooks []claudelaunch.Hook) []claudelaunch.Hook { return hooks[1:] },
		"moved":   func(hooks []claudelaunch.Hook) []claudelaunch.Hook { hooks[0].Matcher = "other"; return hooks },
		"async flipped": func(hooks []claudelaunch.Hook) []claudelaunch.Hook {
			hooks[0].Async = !hooks[0].Async
			return hooks
		},
	} {
		for _, started := range []int64{50, 200} {
			t.Run(fmt.Sprintf("%s/born_%d", name, started), func(t *testing.T) {
				changed := parsed
				changed.Hooks = change(append([]claudelaunch.Hook(nil), parsed.Hooks...))
				verdict, reason := classifySpawn(
					changed,
					spawnObservation{StartedUnix: started},
					machine.EffectiveClaude(1),
					home,
					100,
					nil,
				)
				want := spawnViolation
				if started < 100 {
					want = spawnPredatesLayer
				}
				if verdict != want || reason != reasons[started] {
					t.Errorf("%s: reason = %q, want %q", verdict, reason, reasons[started])
				}
			})
		}
	}
}

// A project's claude.settings may change a launch default's value but a launch without the key
// bypassed the door.
func TestSpawnAuditLaunchDefaultKeys(t *testing.T) {
	home := t.TempDir()
	machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}}
	launch, err := claudelaunch.Render(
		claudelaunch.Request{Home: home, Settings: map[string]any{"outputStyle": "Explanatory"}},
		machine,
	)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := claudelaunch.Parse(append([]string{launch.Binary}, launch.Argv...))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Settings["outputStyle"]; got != "Explanatory" {
		t.Fatalf("rendered outputStyle = %v, want Explanatory", got)
	}
	verdict, reason := classifySpawn(
		parsed,
		spawnObservation{StartedUnix: 200},
		machine.EffectiveClaude(1),
		home,
		100,
		nil,
	)
	if verdict != spawnInjected {
		t.Errorf("a changed default: %s: %s, want %s", verdict, reason, spawnInjected)
	}
	dropped := parsed
	dropped.Settings = maps.Clone(parsed.Settings)
	delete(dropped.Settings, "showThinkingSummaries")
	verdict, reason = classifySpawn(
		dropped,
		spawnObservation{StartedUnix: 200},
		machine.EffectiveClaude(1),
		home,
		100,
		nil,
	)
	want := "missing --settings showThinkingSummaries from the launch defaults — some spawn site bypassed the door"
	if verdict != spawnViolation || reason != want {
		t.Errorf("a dropped default: %s: %q, want %s: %q", verdict, reason, spawnViolation, want)
	}
	// A key claude.settings nulls is not missing: its launches carry none.
	nulled := machine.EffectiveClaude(1)
	nulled.Settings = map[string]any{"showThinkingSummaries": nil}
	verdict, reason = classifySpawn(dropped, spawnObservation{StartedUnix: 200}, nulled, home, 100, nil)
	if verdict != spawnInjected {
		t.Errorf("a configured null: %s: %s, want %s", verdict, reason, spawnInjected)
	}
}

func TestSpawnAuditBypassAndUndecodable(t *testing.T) {
	home := t.TempDir()
	prefs := config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}
	observation := spawnObservation{Socket: "cc-bypassed", PID: 45, Argv: []string{"claude"}, StartedUnix: 200}
	parsed := mustParseSpawn(t, observation.Argv)
	if verdict, reason := classifySpawn(
		parsed,
		observation,
		prefs,
		home,
		100,
		nil,
	); verdict != spawnViolation ||
		!strings.Contains(reason, "bypassed") {
		t.Fatalf("%s: %s", verdict, reason)
	}
	undecodable := spawnObservation{Socket: "cc-broken", PID: 46, Argv: []string{"claude", "--settings", "{"}}
	if warning := decodeSpawn(&undecodable); !strings.Contains(warning, "cc-broken pid=46: argv undecodable:") {
		t.Fatalf("warning = %q", warning)
	} else if warnings := spawnAuditUnreadWarnings(&bytes.Buffer{}, []string{warning}); warnings == 0 {
		t.Fatal("undecodable argv did not count as unread")
	}
}

func TestSpawnAuditMatchesAccountByProcessConfigDir(t *testing.T) {
	root := t.TempDir()
	accountDir := filepath.Join(root, "accounts", "2")
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(accountDir, link); err != nil {
		t.Fatal(err)
	}
	machine := config.Config{
		Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
		Accounts: []config.Account{
			{
				ID:        1,
				ConfigDir: testjail.Place("/accounts/1"),
				Claude:    &config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
			},
			{ID: 2, ConfigDir: accountDir, Claude: &config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}},
		},
	}
	for _, test := range []struct {
		dir    string
		want   int
		reason string
	}{
		{accountDir, 2, ""},
		{accountDir + "/", 2, ""},
		{link, 2, ""},
		{testjail.Place("/accounts/1/"), 1, ""},
		{testjail.Place("/unknown"), 0, "account unmatched; policy unverified"},
		{"", 0, "account unmatched; policy unverified"},
	} {
		t.Run(test.dir, func(t *testing.T) {
			got, reason := spawnAccount(
				machine,
				1,
				spawnObservation{Environ: map[string]string{"CLAUDE_CONFIG_DIR": test.dir}},
			)
			if got != test.want || reason != test.reason {
				t.Fatalf("dir %s: account=%d reason=%q", test.dir, got, reason)
			}
		})
	}
	got, reason := spawnAccount(machine, 1, spawnObservation{EnvironErr: errors.New("denied")})
	if got != 0 || !strings.Contains(reason, "unreadable") {
		t.Fatalf("account=%d reason=%q", got, reason)
	}
	t.Run("empty roster", func(t *testing.T) {
		got, reason := spawnAccount(
			config.Config{},
			1,
			spawnObservation{Environ: map[string]string{"CLAUDE_CONFIG_DIR": "/srv/acct"}},
		)
		if got != 1 || reason != "" {
			t.Fatalf("empty roster: account=%d reason=%q", got, reason)
		}
	})
}

func TestSpawnAuditMissingPromptMaterial(t *testing.T) {
	for _, test := range []struct {
		name      string
		prefs     config.ClaudePrefs
		loaded    string // a machine file whose effective prefs replace prefs
		clone     bool   // a Professor clone is recorded in home
		started   int64
		promptErr error
		verdict   spawnVerdict
		reason    string
	}{
		{
			name:      "composed prompt unavailable",
			prefs:     config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
			started:   200,
			promptErr: errors.New("resolve composed harness prompt: no source repository recorded"),
			verdict:   spawnViolation,
			reason:    "no --system-prompt-file prompt material — composed prompt unavailable (resolve composed harness prompt: no source repository recorded); every door omits the flag until it exists: update or restore the clone, then reload",
		},
		{
			name:    "mode unset in the machine file",
			loaded:  `{"version":2,"claude":{"systemPrompt":null}}`,
			clone:   true,
			started: 200,
			verdict: spawnViolation,
			reason:  "no --system-prompt-file prompt material — some spawn site bypassed the door",
		},
		{
			name:    "mode unset with no clone recorded is production",
			loaded:  `{"version":2,"claude":{"systemPrompt":null}}`,
			started: 200,
			verdict: spawnViolation,
			reason:  "missing --settings cleanupPeriodDays from the launch defaults — some spawn site bypassed the door",
		},
		{
			name:    "age carried",
			prefs:   config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction},
			started: 50,
			verdict: spawnPredatesLayer,
			reason:  "missing --settings cleanupPeriodDays from the launch defaults (born 50s before the current spawn door)",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if test.clone {
				if err := paths.WriteSourceRepoMarker(home, t.TempDir()); err != nil {
					t.Fatal(err)
				}
			}
			prefs := test.prefs
			if test.loaded != "" {
				path := filepath.Join(t.TempDir(), config.FileName)
				writeDoctorBenchFile(t, path, test.loaded)
				machine, err := config.Load(path, t.TempDir(), nil)
				if err != nil {
					t.Fatal(err)
				}
				prefs = machine.EffectiveClaude(1)
			}
			observation := spawnObservation{Argv: []string{"claude"}, StartedUnix: test.started}
			verdict, reason := classifySpawn(
				mustParseSpawn(t, observation.Argv),
				observation,
				prefs,
				home,
				100,
				test.promptErr,
			)
			if verdict != test.verdict || reason != test.reason {
				t.Fatalf("%s: %s; want %s: %s", verdict, reason, test.verdict, test.reason)
			}
		})
	}
}

func TestPrintSpawnAuditCountsUndecodableSeats(t *testing.T) {
	pinSpawnDoor(t)
	home := t.TempDir()
	machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}}
	launch, err := claudelaunch.Render(claudelaunch.Request{Home: home}, machine)
	if err != nil {
		t.Fatal(err)
	}
	previous := spawnObservationsProbe
	t.Cleanup(func() { spawnObservationsProbe = previous })
	for _, test := range []struct {
		name   string
		unread []string
		want   string
	}{
		{name: "undecodable seat", want: "doctor: spawn-audit: INJECTED cc-b pid=2 — production payload and registry hooks\ndoctor: spawn-audit: policy=production chats=2 injected=1 predates-layer=0 violations=0 undecodable=1 unverified=0 (age signal: 2023-11-14T22:13:20Z, the later of mtime of {root}/001/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/002/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/002/.local/share/pfm/install/source-repo: no such file or directory))\ndoctor: spawn-audit: 1 seat(s) could NOT be audited: cc-a pid=1: argv undecodable: --settings: unexpected end of JSON input; left to Claude as written\n"},
		{name: "other probe warning", unread: []string{"cc-c pid=3: environment unreadable"}, want: "doctor: spawn-audit: INJECTED cc-b pid=2 — production payload and registry hooks\ndoctor: spawn-audit: policy=production chats=2 injected=1 predates-layer=0 violations=0 undecodable=1 unverified=0 (age signal: 2023-11-14T22:13:20Z, the later of mtime of {root}/001/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/002/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/002/.local/share/pfm/install/source-repo: no such file or directory))\ndoctor: spawn-audit: 2 seat(s) could NOT be audited: cc-a pid=1: argv undecodable: --settings: unexpected end of JSON input; left to Claude as written; cc-c pid=3: environment unreadable\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			spawnObservationsProbe = func(context.Context, paths.Values, config.Config, clock.Clock) ([]spawnObservation, []string, error) {
				return []spawnObservation{
					{Socket: "cc-a", PID: 1, Argv: []string{"claude", "--settings", "{"}},
					{
						Socket:  "cc-b",
						PID:     2,
						Argv:    append([]string{launch.Binary}, launch.Argv...),
						Environ: map[string]string{},
					},
				}, append([]string(nil), test.unread...), nil
			}
			var out bytes.Buffer
			warnings := printSpawnAuditDoctorWithClock(
				t.Context(),
				&out,
				paths.Values{Home: home},
				machine,
				1,
				clock.NewFake(time.Now()),
			)
			if got := rooted(out.String(), filepath.Dir(home)); warnings != 1 || got != test.want {
				t.Errorf("warnings=%d output = %q, want %q", warnings, got, test.want)
			}
		})
	}
}

func doctorProfessorPromptPath(t *testing.T, home string) string {
	t.Helper()
	if err := paths.WriteSourceRepoMarker(home, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	path, err := action.ProfessorPromptPath(home)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClassifyRolePromptSeparatesSoundMismatchAndUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "role-prompt-cc-reviewer.md")
	for _, testCase := range []struct {
		name       string
		read       rolePromptRead
		want       rolePromptOutcome
		wantReason string
	}{
		{
			name:       "sound role seat",
			read:       rolePromptRead{role: "reviewer", prompt: "fleet and role", found: true},
			want:       rolePromptOK,
			wantReason: "reviewer",
		},
		{
			name: "marker missing",
			read: rolePromptRead{
				found: true,
				err:   errors.New("agent role: seat prompt has no valid role marker"),
			},
			want:       rolePromptMismatch,
			wantReason: "no valid role marker",
		},
		{
			name: "empty role",
			read: rolePromptRead{
				found: true,
				err:   errors.New("agent role: seat prompt has an empty role marker"),
			},
			want:       rolePromptMismatch,
			wantReason: "empty role marker",
		},
		{
			name:       "empty channel",
			read:       rolePromptRead{role: "reviewer", found: true},
			want:       rolePromptMismatch,
			wantReason: "empty prompt channel",
		},
		{
			name: "file unreadable",
			read: rolePromptRead{
				found: true,
				err: &os.PathError{
					Op:   "open",
					Path: path,
					Err:  errors.New("permission denied"),
				},
			},
			want:       rolePromptCheckFailed,
			wantReason: "permission denied",
		},
		{
			name:       "file deleted",
			read:       rolePromptRead{},
			want:       rolePromptCheckFailed,
			wantReason: "does not exist",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			outcome, reason := classifyRolePrompt(path, testCase.read)
			if outcome != testCase.want {
				t.Fatalf("classifyRolePrompt = %s (%s), want %s", outcome, reason, testCase.want)
			}
			if !strings.Contains(reason, path) || !strings.Contains(reason, testCase.wantReason) {
				t.Fatalf("reason %q does not name path %q and deciding signal %q", reason, path, testCase.wantReason)
			}
		})
	}
}

func TestPrintSpawnRoleAuditReportsRowsCountsAndWarnings(t *testing.T) {
	sidDir := t.TempDir()
	soundPath := mustDoctorSeatPromptPath(t, sidDir, "cc-sound", "%2")
	if err := agentrole.WriteSeatPrompt(
		sidDir, "cc-sound", "%2", "<!-- pfm agent-role: reviewer -->\nrole prompt",
	); err != nil {
		t.Fatal(err)
	}
	mismatchPath := mustDoctorSeatPromptPath(t, sidDir, "cc-mismatch", "")
	if err := os.WriteFile(mismatchPath, []byte("not a role marker\nrole prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	unreadablePath := mustDoctorSeatPromptPath(t, sidDir, "cc-deleted", "")
	stagedPath := doctorProfessorPromptPath(t, t.TempDir())

	proc := fakeProcFS{
		cmdlines: map[int][]string{
			101: {"claude", "--system-prompt-file", soundPath},
			102: {"claude", "--system-prompt-file", mismatchPath},
			103: {"claude", "--system-prompt-file", unreadablePath},
			104: {"claude", "--system-prompt-file", stagedPath},
		},
		parents: map[int]int{},
	}
	observations := make([]spawnObservation, 0, len(proc.cmdlines))
	for pid := 101; pid <= 104; pid++ {
		resolvedPID, argv, found, err := resolveClaudeProcess(proc, pid, "claude")
		if err != nil || !found {
			t.Fatalf("resolve pid %d = pid %d found %v err %v", pid, resolvedPID, found, err)
		}
		observations = append(observations, spawnObservation{
			Socket: fmt.Sprintf("cc-role-%d", pid),
			PID:    resolvedPID,
			Argv:   argv,
		})
	}

	var stdout bytes.Buffer
	if warnings := printSpawnRoleAudit(&stdout, observations); warnings != 1 {
		t.Fatalf("role audit warnings = %d, want 1: %q", warnings, stdout.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"ROLE-OK cc-role-101 pid=101",
		"role=reviewer",
		soundPath,
		"ROLE-MISMATCH cc-role-102 pid=102",
		mismatchPath,
		"no valid role marker",
		"ROLE-CHECK-FAILED cc-role-103 pid=103",
		unreadablePath,
		"does not exist",
		"role-seats=3 ok=1 mismatched=1 unreadable=1",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("role audit output missing %q: %q", want, output)
		}
	}
	if strings.Contains(output, stagedPath) || strings.Contains(output, "cc-role-104") {
		t.Fatalf("ordinary composed prompt produced a role row: %q", output)
	}
}

func TestPrintSpawnRoleAuditSoundSeatDoesNotWarn(t *testing.T) {
	sidDir := t.TempDir()
	path := mustDoctorSeatPromptPath(t, sidDir, "cc-sound", "")
	if err := agentrole.WriteSeatPrompt(
		sidDir, "cc-sound", "", "<!-- pfm agent-role: reviewer -->\nrole prompt",
	); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	warnings := printSpawnRoleAudit(&stdout, []spawnObservation{{
		Socket: "cc-sound",
		PID:    101,
		Argv:   []string{"claude", "--system-prompt-file", path},
	}})
	if warnings != 0 {
		t.Fatalf("sound role seat changed the warning count by %d: %q", warnings, stdout.String())
	}
	if !strings.Contains(stdout.String(), "role-seats=1 ok=1 mismatched=0 unreadable=0") {
		t.Fatalf("sound role seat counts = %q", stdout.String())
	}
}

func mustDoctorSeatPromptPath(t *testing.T, sidDir, socket, pane string) string {
	t.Helper()
	path, err := agentrole.SeatPromptPath(sidDir, socket, pane)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrintSpawnRoleAuditSaysNothingWithoutRoleSeats(t *testing.T) {
	var stdout bytes.Buffer
	observations := []spawnObservation{{
		Socket: "cc-ordinary",
		PID:    41,
		Argv:   []string{"claude", "--system-prompt-file", doctorProfessorPromptPath(t, t.TempDir())},
	}}
	if warnings := printSpawnRoleAudit(&stdout, observations); warnings != 0 {
		t.Fatalf("ordinary seats warned %d times", warnings)
	}
	if stdout.Len() != 0 {
		t.Fatalf("ordinary seats produced role audit output: %q", stdout.String())
	}
}

// Production configures no prompt material, so an audit that classified every
// seat would report a fleet-wide violation. The check must say it has nothing
// to assert instead — and must never print the clean-audit wording.
func TestSpawnAuditRunsUnderProductionPolicy(t *testing.T) {
	var stdout bytes.Buffer
	machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction}}
	resolved := paths.Values{Home: t.TempDir(), TmuxDir: filepath.Join(t.TempDir(), "not-a-directory")}
	if err := os.WriteFile(resolved.TmuxDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	warnings := printSpawnAuditDoctor(context.Background(), &stdout, resolved, machine, 1)
	if got, want := fmt.Sprintf(
		"%d %s",
		warnings,
		rooted(stdout.String(), filepath.Dir(resolved.Home)),
	), "1 doctor: spawn-audit: CHECK FAILED to run (probe tmux sockets under {root}/002/not-a-directory: read tmux socket directory: open {root}/002/not-a-directory: not a directory) — live chats unaudited\n"; got != want {
		t.Errorf("production audit = %q, want %q", got, want)
	}
}

// A tmux directory that cannot be read is a FAILED audit, never an empty one.
func TestSpawnAuditFailureNeverReadsAsNoChats(t *testing.T) {
	var stdout bytes.Buffer
	machine := config.Config{Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor}}
	resolved := paths.Values{Home: t.TempDir(), TmuxDir: filepath.Join(t.TempDir(), "not-a-directory")}
	if err := os.WriteFile(resolved.TmuxDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	warnings := printSpawnAuditDoctor(context.Background(), &stdout, resolved, machine, 1)
	line := stdout.String()
	if warnings == 0 {
		t.Fatalf("unreadable socket directory reported no warning: %q", line)
	}
	if !strings.Contains(line, "CHECK FAILED to run") {
		t.Fatalf("failed audit line = %q", line)
	}
	if strings.Contains(line, "no live Claude chats found") {
		t.Fatalf("a failed audit rendered as an empty one: %q", line)
	}
}

// fakeProcFS serves a hand-built process table to the resolver tests.
type fakeProcFS struct {
	cmdlines map[int][]string
	parents  map[int]int
}

func (fake fakeProcFS) PIDs() ([]int, error) {
	pids := make([]int, 0, len(fake.cmdlines))
	for pid := range fake.cmdlines {
		pids = append(pids, pid)
	}
	return pids, nil
}

func (fake fakeProcFS) Cmdline(pid int) ([]string, error) {
	argv, ok := fake.cmdlines[pid]
	if !ok {
		return nil, errors.New("no such process")
	}
	return argv, nil
}

func (fake fakeProcFS) Environ(int) (map[string]string, error) {
	return map[string]string{}, nil
}

func (fake fakeProcFS) FDLinks(int) ([]gather.FDLink, error) { return nil, nil }

func (fake fakeProcFS) Stat(pid int) (gather.ProcStat, error) {
	if _, ok := fake.cmdlines[pid]; !ok {
		return gather.ProcStat{}, errors.New("no such process")
	}
	return gather.ProcStat{ParentPID: fake.parents[pid]}, nil
}

// The claude launcher execs the version-named file
// (~/.local/share/claude/versions/2.1.250), so a live seat's argv[0] basename
// is a version string, never "claude". The resolver must identify it through
// the fleet's one matcher or the audit reports a live fleet as empty.
func TestResolveClaudeProcessMatchesVersionNamedBinary(t *testing.T) {
	proc := fakeProcFS{
		cmdlines: map[int][]string{
			100: {"zsh"},
			101: {"/srv/seat/.local/share/claude/versions/2.1.250", "--system-prompt-file", "/p.md"},
		},
		parents: map[int]int{101: 100},
	}
	pid, argv, found, err := resolveClaudeProcess(proc, 100, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("version-named claude binary was not recognized — a live seat renders as an empty pane")
	}
	if pid != 101 {
		t.Fatalf("resolved pid = %d, want 101", pid)
	}
	if len(argv) == 0 || argv[0] != "/srv/seat/.local/share/claude/versions/2.1.250" {
		t.Fatalf("resolved argv = %q", argv)
	}
}

// TestSpawnDoorStampIsTheLaterOfThePromptAndTheInstalledBinary pins the
// spawn-audit age regression. The --settings flag shipped after the prompt,
// and an install that leaves the prompt's bytes alone never moves its mtime,
// so a stamp read from the prompt alone put every chat an older pfm launched
// "after the layer": `violations=5` on a healthy host, doctor exit 1, and
// pfm update rolled itself back.
func TestSpawnDoorStampIsTheLaterOfThePromptAndTheInstalledBinary(t *testing.T) {
	home := t.TempDir()
	prompt := doctorProfessorPromptPath(t, home)
	binary := filepath.Join(t.TempDir(), "pfm")
	for _, path := range []string{prompt, binary} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	promptAt, binaryAt := time.Unix(1_700_000_000, 0), time.Unix(1_700_500_000, 0)
	if err := os.Chtimes(prompt, promptAt, promptAt); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(binary, binaryAt, binaryAt); err != nil {
		t.Fatal(err)
	}
	previous := spawnDoorExecutable
	t.Cleanup(func() { spawnDoorExecutable = previous })
	spawnDoorExecutable = func() (string, error) { return binary, nil }

	stamp, signal, promptErr := spawnDoorStamp(home)
	if promptErr != nil || stamp != binaryAt.Unix() || !strings.Contains(signal, prompt) ||
		!strings.Contains(signal, binary) {
		t.Fatalf("spawnDoorStamp = %d %q; want the binary's %d with both inputs named", stamp, signal, binaryAt.Unix())
	}
	// Launched by an older pfm between the prompt and the binary: prompt
	// carried, --settings not. History, not a broken door.
	seat := spawnObservation{
		Argv:        []string{"claude", "--system-prompt-file", prompt},
		Environ:     map[string]string{},
		StartedUnix: promptAt.Unix() + 3600,
	}
	if verdict, reason := classifySpawn(
		mustParseSpawn(t, seat.Argv),
		seat,
		config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
		home,
		stamp,
		nil,
	); verdict != spawnPredatesLayer {
		t.Fatalf("older seat = %s (%s), want %s", verdict, reason, spawnPredatesLayer)
	}
	// Born after the binary landed and still flagless: the door is broken.
	seat.StartedUnix = binaryAt.Unix() + 60
	if verdict, reason := classifySpawn(
		mustParseSpawn(t, seat.Argv),
		seat,
		config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
		home,
		stamp,
		nil,
	); verdict != spawnViolation {
		t.Fatalf("fresh seat = %s (%s), want %s", verdict, reason, spawnViolation)
	}
	// The binary unreadable: the prompt still stands and the signal says why.
	spawnDoorExecutable = func() (string, error) { return "", errors.New("no executable path") }
	if stamp, signal, promptErr := spawnDoorStamp(
		home,
	); promptErr != nil || stamp != promptAt.Unix() ||
		!strings.Contains(signal, "no executable path") {
		t.Fatalf(
			"unreadable binary: spawnDoorStamp = %d %q; want the prompt's %d and the reason",
			stamp,
			signal,
			promptAt.Unix(),
		)
	}
}

func TestSpawnDoorStampUsesBinaryWhenComposedPromptUnreadable(t *testing.T) {
	home := t.TempDir()
	prompt := doctorProfessorPromptPath(t, home)
	binary := filepath.Join(t.TempDir(), "pfm")
	if err := os.WriteFile(binary, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(binary, at, at); err != nil {
		t.Fatal(err)
	}
	previous := spawnDoorExecutable
	t.Cleanup(func() { spawnDoorExecutable = previous })
	spawnDoorExecutable = func() (string, error) { return binary, nil }
	for _, test := range []struct {
		name string
		home string
		want string
	}{
		{name: "missing prompt", home: home, want: "stat {root}/002/pfm/harness-prompts/generated/claude.md: no such file or directory\n2023-11-14T22:13:20Z, the later of mtime of {root}/003/pfm (unreadable: prompt layer: stat {root}/002/pfm/harness-prompts/generated/claude.md: no such file or directory)"},
		{name: "prompt directory", home: home, want: "{root}/002/pfm/harness-prompts/generated/claude.md is not a regular file\n2023-11-14T22:13:20Z, the later of mtime of {root}/003/pfm (unreadable: prompt layer: {root}/002/pfm/harness-prompts/generated/claude.md is not a regular file)"},
		{name: "no source repository", home: t.TempDir(), want: "resolve generated harness prompt: read source repository marker {root}/004/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/004/.local/share/pfm/install/source-repo: no such file or directory\n2023-11-14T22:13:20Z, the later of mtime of {root}/003/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/004/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/004/.local/share/pfm/install/source-repo: no such file or directory)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.name == "prompt directory" {
				if err := os.MkdirAll(prompt, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			stamp, signal, promptErr := spawnDoorStamp(test.home)
			if got := rooted(
				fmt.Sprintf("%v\n%s", promptErr, signal),
				filepath.Dir(home),
			); stamp != at.Unix() ||
				got != test.want {
				t.Errorf("stamp=%d error and signal = %q, want %q", stamp, got, test.want)
			}
		})
	}
}

func mustParseSpawn(t *testing.T, argv []string) claudelaunch.Parsed {
	t.Helper()
	parsed, err := claudelaunch.Parse(argv)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestSpawnAuditUnverifiablePayload(t *testing.T) {
	for _, tc := range []struct {
		name   string
		argv   []string
		want   spawnVerdict
		reason string
	}{
		{"file settings", []string{"claude", "--settings", "/srv/settings.json"}, spawnVerdict("UNVERIFIED"), "file-backed settings payload unverified; live process settings are unavailable"},
		{"bare resume", []string{"claude", "--resume"}, spawnVerdict("UNVERIFIED"), "resumed argv with no registry payload — original launch payload unverified"},
		{"historical bare resume", []string{"claude", "--resume"}, spawnPredatesLayer, "resumed argv with no registry payload (born 50s before the current spawn door)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed := mustParseSpawn(t, tc.argv)
			start := int64(200)
			if strings.HasPrefix(tc.name, "historical") {
				start = 50
			}
			got, reason := classifySpawn(
				parsed,
				spawnObservation{StartedUnix: start},
				config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction},
				t.TempDir(),
				100,
				nil,
			)
			if got != tc.want || reason != tc.reason {
				t.Errorf("%s: reason = %q, want %q", got, reason, tc.reason)
			}
		})
	}
}

func TestPrintSpawnAuditUnknownAccountStaysUnverified(t *testing.T) {
	pinSpawnDoor(t)
	home := t.TempDir()
	machine := config.Config{
		Claude: config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
		Accounts: []config.Account{
			{
				ID:        1,
				ConfigDir: testjail.Place("/accounts/1"),
				Claude:    &config.ClaudePrefs{SystemPrompt: config.SystemPromptProfessor},
			},
			{
				ID:        2,
				ConfigDir: testjail.Place("/accounts/2"),
				Claude:    &config.ClaudePrefs{SystemPrompt: config.SystemPromptProduction},
			},
		},
	}
	launch, err := claudelaunch.Render(claudelaunch.Request{Home: home}, config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	previous := spawnObservationsProbe
	t.Cleanup(func() { spawnObservationsProbe = previous })
	var got strings.Builder
	for _, environ := range []map[string]string{nil, {}, {"CLAUDE_CONFIG_DIR": testjail.Place("/unknown")}} {
		spawnObservationsProbe = func(context.Context, paths.Values, config.Config, clock.Clock) ([]spawnObservation, []string, error) {
			return []spawnObservation{
				{
					Socket:  "cc-unknown",
					PID:     22,
					Argv:    append([]string{launch.Binary}, launch.Argv...),
					Environ: environ,
				},
			}, nil, nil
		}
		var out bytes.Buffer
		warnings := printSpawnAuditDoctorWithClock(
			t.Context(),
			&out,
			paths.Values{Home: home},
			machine,
			1,
			clock.NewFake(time.Now()),
		)
		fmt.Fprintf(&got, "%d %s", warnings, rooted(out.String(), filepath.Dir(home)))
	}
	if got, want := got.String(), "1 doctor: spawn-audit: UNVERIFIED cc-unknown pid=22 — account environment unreadable; policy unverified\ndoctor: spawn-audit: policy=per-account chats=1 injected=0 predates-layer=0 violations=0 undecodable=0 unverified=1 (age signal: 2023-11-14T22:13:20Z, the later of mtime of {root}/001/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/002/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/002/.local/share/pfm/install/source-repo: no such file or directory))\n1 doctor: spawn-audit: UNVERIFIED cc-unknown pid=22 — account unmatched; policy unverified\ndoctor: spawn-audit: policy=per-account chats=1 injected=0 predates-layer=0 violations=0 undecodable=0 unverified=1 (age signal: 2023-11-14T22:13:20Z, the later of mtime of {root}/001/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/002/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/002/.local/share/pfm/install/source-repo: no such file or directory))\n1 doctor: spawn-audit: UNVERIFIED cc-unknown pid=22 — account unmatched; policy unverified\ndoctor: spawn-audit: policy=per-account chats=1 injected=0 predates-layer=0 violations=0 undecodable=0 unverified=1 (age signal: 2023-11-14T22:13:20Z, the later of mtime of {root}/001/pfm (unreadable: prompt layer: resolve generated harness prompt: read source repository marker {root}/002/.local/share/pfm/install/source-repo: no source repository recorded: open {root}/002/.local/share/pfm/install/source-repo: no such file or directory))\n"; got != want {
		t.Errorf("unknown-account audits = %q, want %q", got, want)
	}
}

// pinSpawnDoor points the spawn door's age signal at a fixture binary with a
// fixed mtime, so audit rows naming it compare exactly.
func pinSpawnDoor(t *testing.T) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "pfm")
	if err := os.WriteFile(binary, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(binary, at, at); err != nil {
		t.Fatal(err)
	}
	previous := spawnDoorExecutable
	t.Cleanup(func() { spawnDoorExecutable = previous })
	spawnDoorExecutable = func() (string, error) { return binary, nil }
}
