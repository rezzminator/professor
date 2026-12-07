package deps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

func useFixtureEngineAccount(t *testing.T) {
	t.Helper()
	t.Cleanup(engineaccount.Use(&engineaccount.Pair{
		Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
		LaunchUID: os.Getuid(), Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
	}))
}

func TestEngineRunnerStartsTheEngineAsTheAccountOnlyWhenOneIsActive(t *testing.T) {
	env := []string{"HOME=/opt/fixture/home", "PATH=/opt/fixture", "CODEX_HOME=/opt/fixture/home/.codex"}
	argv := []string{"/opt/fixture/codex", "app-server"}
	bare := []string{"codex", "app-server"}
	wrapped := []string{
		"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=HOME,PATH,CODEX_HOME",
		"HOME=/opt/fixture/home", "PATH=/opt/fixture", "/opt/fixture/codex", "app-server",
	}
	for _, test := range []struct {
		name      string
		asAccount bool
		argv      []string
		want      []string
		argv0     string
	}{
		{"no engine account", false, argv, argv, "codex"},
		{"no engine account, bare name", false, bare, bare, "codex"},
		{"engine account", true, argv, wrapped, ""},
		{"engine account, bare name resolved on PATH", true, bare, wrapped, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useFixtureEngineAccount(t)
			}
			argv := test.argv
			fake := &FakeRunner{}
			fake.ScriptLookPath("codex", "/opt/fixture/codex", nil)
			fake.ScriptStart(nil, 4242, nil, nil)
			fake.Script(nil, RunResult{}, nil)
			if _, err := EngineRunner(
				fake,
			).Start(context.Background(), argv, StartOptions{Env: env, Argv0: "codex"}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if _, err := EngineRunner(fake).Run(context.Background(), argv, RunOptions{Env: env}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			starts, calls := fake.Starts(), fake.Calls()
			if len(starts) != 1 || !reflect.DeepEqual(starts[0].Argv, test.want) || starts[0].Opts.Argv0 != test.argv0 {
				t.Fatalf("Start calls = %+v, want argv %q argv0 %q", starts, test.want, test.argv0)
			}
			if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, test.want) {
				t.Fatalf("Run calls = %+v, want argv %q", calls, test.want)
			}
		})
	}
}

func TestSignalAsAccountReadsTheAccountsKill(t *testing.T) {
	kill := []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "LC_ALL=C", "kill", "-15", "--", "-42"}
	for _, test := range []struct {
		name      string
		asAccount bool
		result    RunResult
		want      string
		gone      bool
	}{
		{"no engine account", false, RunResult{}, "signal -42 as the engine account: no engine account with sudo is active", false},
		{"signalled", true, RunResult{}, "<nil>", false},
		{
			"gone", true,
			RunResult{ExitCode: 1, Stderr: []byte("kill: (-42): No such process\n")},
			"signal -42 as the engine account: kill: (-42): No such process: no such process", true,
		},
		{
			"refused", true,
			RunResult{ExitCode: 1, Stderr: []byte("sudo: a password is required\n")},
			"signal -42 as the engine account: kill exited 1: sudo: a password is required", false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useFixtureEngineAccount(t)
			}
			fake := &FakeRunner{}
			fake.Script(nil, test.result, nil)
			previous := accountSignalRunner
			accountSignalRunner = fake
			t.Cleanup(func() { accountSignalRunner = previous })
			err := SignalAsAccount(-42, syscall.SIGTERM)
			if fmt.Sprint(err) != test.want || errors.Is(err, syscall.ESRCH) != test.gone {
				t.Fatalf(
					"SignalAsAccount = %v (gone %t), want %s (gone %t)",
					err,
					errors.Is(err, syscall.ESRCH),
					test.want,
					test.gone,
				)
			}
			if calls := fake.Calls(); test.asAccount && (len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, kill)) {
				t.Fatalf("kill calls = %+v, want %q", calls, kill)
			}
		})
	}
}

func TestKillEngineGroupAlsoKillsTheGroupAsTheAccount(t *testing.T) {
	accountKill := [][]string{{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "LC_ALL=C", "kill", "-9", "--", "-4242"}}
	gone := RunResult{ExitCode: 1, Stderr: []byte("kill: (-4242): No such process\n")}
	for _, test := range []struct {
		name      string
		asAccount bool
		groupErr  error
		relay     RunResult
		want      [][]string
		wantErr   string
	}{
		{"no engine account", false, nil, gone, nil, ""},
		{"no engine account, group kill refused", false, syscall.EPERM, gone, nil, "operation not permitted"},
		{"engine account", true, nil, gone, accountKill, ""},
		{"engine account, only the account's processes left", true, syscall.EPERM, RunResult{}, accountKill, ""},
		{
			"engine account, both kills refused", true, syscall.EPERM,
			RunResult{ExitCode: 1, Stderr: []byte("kill: (-4242): Operation not permitted\n")},
			accountKill,
			"operation not permitted\nsignal -4242 as the engine account: kill exited 1: " +
				"kill: (-4242): Operation not permitted",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useFixtureEngineAccount(t)
			}
			engine := &FakeRunner{}
			engine.ScriptInteractive(nil, InteractiveScript{Pid: 4242, GroupErr: test.groupErr})
			process, err := engine.Start(context.Background(), []string{"/opt/fixture/codex"}, StartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			kill := &FakeRunner{}
			kill.Script(nil, test.relay, nil)
			previous := accountSignalRunner
			accountSignalRunner = kill
			t.Cleanup(func() { accountSignalRunner = previous })
			if err := KillEngineGroup(process); fmt.Sprint(err) != test.wantErr && (err != nil || test.wantErr != "") {
				t.Fatalf("KillEngineGroup = %v, want %q", err, test.wantErr)
			}
			var got [][]string
			for _, call := range kill.Calls() {
				got = append(got, call.Argv)
			}
			lifecycle := engine.LifecycleCalls()
			if !reflect.DeepEqual(got, test.want) || len(lifecycle) == 0 {
				t.Fatalf(
					"account kills = %q, process lifecycle %+v; want %q after the group kill",
					got,
					lifecycle,
					test.want,
				)
			}
		})
	}
}
