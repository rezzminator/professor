package gather_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/gather/gathertest"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// useEngineAccount activates pfm-agent (uid 7002, gid 7003) for launching uid launch.
func useEngineAccount(t *testing.T, launch int) {
	t.Helper()
	t.Cleanup(engineaccount.Use(&engineaccount.Pair{
		Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
		LaunchUID: launch, Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
	}))
}

func TestWrapEngineStartLeavesPfmsClaudeShimToPfm(t *testing.T) {
	shim := filepath.Join(t.TempDir(), "claude")
	if err := testjail.WriteExecutableNeverRun(
		shim,
		[]byte("#!/bin/sh\nexec pfm internal claude-launch \"$@\"\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(filepath.Dir(shim), "claude-engine")
	if err := testjail.WriteExecutableNeverRun(engine, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An engine this user cannot read is never taken for the shim: the door decides it.
	unreadable := filepath.Join(filepath.Dir(shim), "claude-unreadable")
	if err := testjail.WriteExecutableNeverRun(unreadable, []byte("#!/bin/sh\n"), 0o111); err != nil {
		t.Fatal(err)
	}
	env := []string{"CLAUDE_CONFIG_DIR=/opt/fixture/home/.cc/1"}
	for _, test := range []struct {
		name, binary string
		asAccount    bool
		want         []string
	}{
		{"no engine account", engine, false, []string{engine, "-p", "hi"}},
		{"engine account", engine, true, []string{
			"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=CLAUDE_CONFIG_DIR", engine, "-p", "hi",
		}},
		{"pfm's Claude shim as the engine account", shim, true, []string{shim, "-p", "hi"}},
		{"an unreadable engine as the engine account", unreadable, true, []string{
			"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=CLAUDE_CONFIG_DIR", unreadable, "-p", "hi",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useEngineAccount(t, os.Getuid())
			}
			path, argv, err := gather.WrapEngineStart(test.binary, []string{test.binary, "-p", "hi"}, env)
			if err != nil || path != test.want[0] || !reflect.DeepEqual(argv, test.want) {
				t.Fatalf("WrapEngineStart = %q %q %v, want %q %q", path, argv, err, test.want[0], test.want)
			}
		})
	}
}

// The door signals an engine account process of its launching user by relaying the signal as the
// account once the kernel refuses it (EPERM), and refuses a third uid as before.
func TestDoorSignalRelaysToTheEngineAccount(t *testing.T) {
	refused := func(int, syscall.Signal) error { return syscall.EPERM }
	for _, test := range []struct {
		name      string
		asAccount bool
		uid       uint32
		onSignal  func(int, syscall.Signal) error
		relayErr  error
		want      gather.Outcome
		wantErr   string
		relayed   []gathertest.Sent
		delivered []gathertest.Sent
	}{
		{"own process", true, doorUID, nil, nil, gather.OutcomeSent, "<nil>", nil, sentTo(300, syscall.SIGTERM)},
		{"account process", true, 7002, refused, nil, gather.OutcomeSent, "<nil>", sentTo(300, syscall.SIGTERM), nil},
		{
			"account process gone before the relay", true, 7002, refused,
			fmt.Errorf("kill: (300): No such process: %w", syscall.ESRCH), gather.OutcomeGone, "<nil>", sentTo(300, syscall.SIGTERM), nil,
		},
		{
			"account process with no engine account", false, 7002, refused, nil, 0,
			"pid 300: signal refused: runs as uid 7002, not 501", nil, nil,
		},
		{"third uid", true, 7005, refused, nil, 0, "pid 300: signal refused: runs as uid 7005, not 501", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useEngineAccount(t, doorUID)
			}
			var relayed []gathertest.Sent
			previous := *gather.SignalAsAccountForTest
			*gather.SignalAsAccountForTest = func(pid int, sig syscall.Signal) error {
				relayed = append(relayed, gathertest.Sent{PID: pid, Sig: sig})
				return test.relayErr
			}
			t.Cleanup(func() { *gather.SignalAsAccountForTest = previous })
			table := newDoorTable()
			table.Processes[300].UID = test.uid
			kernel := &gathertest.Kernel{OnSignal: test.onSignal}
			target := doorTarget()
			target.UID = test.uid
			got, err := gathertest.Door(table, kernel, doorUID, 99).
				Signal(gather.Target{Identity: target}, syscall.SIGTERM)
			if got != test.want || fmt.Sprint(err) != test.wantErr || !reflect.DeepEqual(relayed, test.relayed) ||
				!reflect.DeepEqual(kernel.Sent, test.delivered) {
				t.Fatalf("Signal = %v, %v, relayed %v, delivered %v; want %v, %s, relayed %v, delivered %v",
					got, err, relayed, kernel.Sent, test.want, test.wantErr, test.relayed, test.delivered)
			}
			if test.wantErr != "<nil>" && !errors.Is(err, gather.ErrRefused) {
				t.Fatalf("Signal error %v is not ErrRefused", err)
			}
		})
	}
}
