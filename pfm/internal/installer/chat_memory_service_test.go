package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// The chat memory service follows chat.memoryLimitGB: installed and started while it is set, restarted for a
// new pfm binary, and gone with its limit lifted from the running chats once it is unset or pfm is removed.
func TestChatMemoryServiceFollowsItsKey(t *testing.T) {
	t.Parallel()
	const (
		unit    = "pfm-chat-memory.service"
		enable  = "systemctl --user enable --now " + unit
		reload  = "systemctl --user daemon-reload"
		restart = "systemctl --user restart " + unit
		scope   = "pfmchat-7-70.scope"
		lift    = "busctl --user call org.freedesktop.systemd1 /org/freedesktop/systemd1 " +
			"org.freedesktop.systemd1.Manager SetUnitProperties sba(sv) " + scope +
			" true 2 MemoryMax t 18446744073709551615 MemorySwapMax t 18446744073709551615"
		units = "pfm-name-sync.path pfm-name-sync.timer pfm-schedule.timer pfm-statusline.service " + unit
	)
	for _, kind := range schedulerKinds {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			home, root := t.TempDir(), t.TempDir()
			limited := filepath.Join(
				root,
				servicemanager.UserManagerGroup(servicemanager.UID()),
				"pfmchats.slice",
				scope,
			)
			writeFixture(t, filepath.Join(root, "cgroup.controllers"), "memory")
			for name, content := range map[string]string{
				"memory.max": "1073741824", "memory.swap.max": "0", "memory.current": "0", "memory.events": "oom_kill 0",
			} {
				writeFixture(t, filepath.Join(limited, name), content+"\n")
				writeFixture(t, filepath.Join(limited, "jobs", name), content+"\n")
			}
			// What an ended chat of this install left running in that scope: the lift reaches it for that.
			procRoot := t.TempDir()
			for name, content := range map[string]string{
				"stat":    "41 (job) S 1 " + strings.Repeat("0 ", 17) + "410 0",
				"status":  fmt.Sprintf("Name:\tjob\nState:\tS\nUid:\t%[1]d\t%[1]d\t%[1]d\t%[1]d\nThreads:\t1", servicemanager.UID()),
				"cmdline": "job", "environ": paths.EnvInstallMark + "=" + paths.InstallMark(home) + "\x00",
				"cgroup": "0::" + strings.TrimPrefix(limited, root) + "/", "oom_score_adj": "0",
			} {
				writeFixture(t, filepath.Join(procRoot, "41", name), content+"\n")
			}
			binary := filepath.Join(home, ".local", "bin", "pfm")
			writeFixture(t, binary, "build one")
			directory := filepath.Join(home, ".config", "systemd", "user")
			files := []string{
				filepath.Join(directory, unit), filepath.Join(directory, "default.target.wants", unit),
				filepath.Join(managedRootForHome(home), "chat-memory-service.sha256"),
			}
			runner := &fakeRunner{manager: true}
			for _, step := range []struct {
				name    string
				mode    Mode
				limitGB int
				state   string
				binary  string
				want    []string
				files   bool
			}{
				{"never set", ModeApply, 0, "inactive", "", nil, false},
				{"set", ModeApply, 24, "inactive", "", []string{enable}, true},
				{"unchanged", ModeApply, 24, "active", "", []string{enable}, true},
				{"another limit", ModeApply, 8, "active", "", []string{enable}, true},
				{"a new binary", ModeApply, 8, "active", "build two", []string{enable, reload, restart}, true},
				{"unset", ModeApply, 0, "active", "", []string{"systemctl --user disable --now " + unit, lift}, false},
				{"still unset", ModeApply, 0, "inactive", "", nil, false},
				{"set again", ModeApply, 8, "inactive", "", []string{enable}, true},
				{"removed", ModeUninstall, 8, "active", "", []string{
					"systemctl --user stop " + units, "systemctl --user disable " + units, lift,
				}, false},
			} {
				if step.binary != "" {
					writeFixture(t, binary, step.binary)
				}
				runner.calls, runner.chatMemoryState = nil, step.state
				if _, err := Run(context.Background(), Options{
					MCPConfigPath: testConfigPath(t), Sleep: func(time.Duration) {}, Mode: step.mode, Home: home,
					Runner: runner, scheduler: schedulerFor(kind), ChatMemoryLimitGB: step.limitGB,
					cgroups: gather.Cgroups{Proc: procRoot, Root: root},
				}); err != nil {
					t.Fatalf("%s: %v", step.name, err)
				}
				var calls []string
				for index, call := range runner.calls {
					if call == restart && runner.calls[index-1] == reload {
						calls = append(calls, reload)
					}
					if (strings.Contains(call, "chat-memory") || strings.HasPrefix(call, "busctl")) &&
						!strings.Contains(call, " show ") {
						calls = append(calls, call)
					}
				}
				if step.name == "set" && kind == servicemanager.KindSystemd {
					// A crash loop must never leave the service down for good: no start limit.
					content, err := os.ReadFile(files[0])
					head, _, _ := strings.Cut(string(content), "[Service]")
					if err != nil || !slices.Contains(strings.Split(head, "\n"), "StartLimitIntervalSec=0") {
						t.Fatalf("[Unit] of %s = %q, %v, want StartLimitIntervalSec=0", files[0], head, err)
					}
				}
				want, present := step.want, step.files
				if kind != servicemanager.KindSystemd {
					want, present = nil, false
				}
				if !slices.Equal(calls, want) {
					t.Fatalf("%s calls = %q, want %q", step.name, calls, want)
				}
				for _, path := range files {
					if _, err := os.Lstat(path); (err == nil) != present {
						t.Fatalf("%s: %s present = %t, want %t (%v)", step.name, path, err == nil, present, err)
					}
				}
			}
			if kind != servicemanager.KindSystemd {
				return
			}
			for _, name := range []string{"memory.max", "memory.swap.max"} {
				path := filepath.Join(limited, "jobs", name)
				if got, err := os.ReadFile(path); err != nil || string(got) != "max" {
					t.Fatalf("%s = %q, %v, want the lift to reach the jobs", path, got, err)
				}
			}
			// A lift that fails keeps the unit file, so the next install tries again.
			options := Options{
				MCPConfigPath: testConfigPath(t), Sleep: func(time.Duration) {}, Mode: ModeApply, Home: home,
				Runner: runner, scheduler: schedulerFor(kind), ChatMemoryLimitGB: 8,
				cgroups: gather.Cgroups{Proc: procRoot, Root: root},
			}
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatalf("set: %v", err)
			}
			options.ChatMemoryLimitGB = 0
			writeFixture(t, filepath.Join(limited, "memory.events"), "oom 0\n")
			if _, err := Run(context.Background(), options); err == nil {
				t.Fatal("an install whose lift failed reported no error")
			}
			if _, err := os.Lstat(files[0]); err != nil {
				t.Fatalf("the unit file went before its limit was lifted: %v", err)
			}
			writeFixture(t, filepath.Join(limited, "memory.events"), "oom_kill 0\n")
			runner.calls = nil
			if _, err := Run(context.Background(), options); err != nil {
				t.Fatalf("unset again: %v", err)
			}
			if _, err := os.Lstat(files[0]); !errors.Is(err, fs.ErrNotExist) || !slices.Contains(runner.calls, lift) {
				t.Fatalf("unit file %v, calls %q, want it gone after %q", err, runner.calls, lift)
			}
			// An uninstall lifts the running chats' limits with the unit file already gone too, stops a service
			// still running without one, and says what to run when the lift fails.
			uninstall := Options{
				MCPConfigPath: testConfigPath(t), Sleep: func(time.Duration) {}, Mode: ModeUninstall, Home: home,
				Runner: runner, scheduler: schedulerFor(kind), cgroups: gather.Cgroups{Proc: procRoot, Root: root},
			}
			events := filepath.Join(limited, "memory.events")
			writeFixture(t, events, "oom 0\n")
			runner.calls, runner.chatMemoryState = nil, "active"
			const retry = "; the chats keep that limit until they end: run pfm uninstall again to lift it"
			if _, err := Run(context.Background(), uninstall); err == nil || !strings.HasSuffix(err.Error(), retry) {
				t.Fatalf("uninstall whose lift failed = %v, want it to end %q", err, retry)
			}
			if !slices.Contains(runner.calls, "systemctl --user stop "+unit) {
				t.Fatalf("calls = %q, want the service without a unit file stopped", runner.calls)
			}
			writeFixture(t, events, "oom_kill 0\n")
			runner.calls, runner.chatMemoryState = nil, "inactive"
			if _, err := Run(context.Background(), uninstall); err != nil || !slices.Contains(runner.calls, lift) {
				t.Fatalf("uninstall again = %v, calls %q, want %q", err, runner.calls, lift)
			}
		})
	}
}
