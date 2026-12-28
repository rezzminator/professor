package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestChatIsToldOnceAMinute(t *testing.T) {
	host := killHost(t)
	told := func() string {
		t.Helper()
		message, _ := testwait.Receive(t, "a message to the chat", host.messages)
		host.keeper.settle(context.Background())
		return message
	}
	silent := func() {
		t.Helper()
		if host.keeper.inFlight != 0 {
			t.Fatalf("%d messages on their way, want none", host.keeper.inFlight)
		}
	}
	host.refuse = errors.New("the chat is busy")
	host.end(103)
	host.memory(chatA, 900, 1)
	host.mustPass()
	const seat = "seat:seat-a "
	if got, want := told(), seat+killedOne+workerDied+rerunOne; got != want {
		t.Fatalf("told %q\nwant %q", got, want)
	}
	if !strings.Contains(host.log.String(), "tell chat a what was stopped: the chat is busy\n") {
		t.Fatalf("a refused message is not told: %s", host.log.String())
	}
	host.refuse = nil
	host.end(104)
	host.memory(chatA, 100, 2)
	host.clock.Advance(tellInterval - time.Nanosecond)
	host.mustPass()
	silent()
	host.clock.Advance(time.Nanosecond)
	host.mustPass()
	if got, want := told(), seat+killedMany+workerDied+", `smaller` (pid 104, holding 0.3 GB)"+rerunMany; got != want {
		t.Fatalf("told %q\nwant %q", got, want)
	}
	host.clock.Advance(time.Hour)
	host.mustPass()
	silent()

	// A message crosschat keeps for a chat that does not take it is told in the log, and not sent a second time.
	host.start(running{pid: 109, parent: 102, argv: "later", megabytes: 600, group: host.group(102)})
	host.memory(chatA, 900, 2)
	host.mustPass()
	host.refuse = fmt.Errorf("%w: queued to a", errWaits)
	host.end(109)
	host.memory(chatA, 100, 3)
	host.mustPass()
	if got, want := told(), seat+killedOne+"`later` (pid 109, holding 0.6 GB)"+rerunOne; got != want {
		t.Fatalf("told %q\nwant %q", got, want)
	}
	const waits = "tell chat a what was stopped: the message waits in crosschat: queued to a\n"
	if log, alarm := host.log.String(), host.alarm.String(); strings.Count(log, waits) != 1 ||
		strings.Count(alarm, waits) != 1 {
		t.Fatalf("a waiting message is not told once: %s\n%s", log, alarm)
	}
	host.refuse = nil
	host.clock.Advance(time.Hour)
	host.mustPass()
	silent()

	// A chat whose engine is gone gets the log line alone: a message would start it again.
	host.memory(chatA, 900, 3)
	host.start(running{pid: 107, parent: 102, argv: "last", megabytes: 600, group: host.group(102)})
	host.mustPass()
	host.log.Reset()
	host.end(101, 107)
	host.memory(chatA, 100, 4)
	host.mustPass()
	silent()
	if got, want := host.log.String(), "pfm internal chat-memory: chat a: "+killedOne+"`last` (pid 107, holding 0.6 GB)"+rerunOne+"\n"; got != want {
		t.Fatalf("log = %q\nwant  %q", got, want)
	}

	// Its engine back, the chat is told.
	host.start(
		running{pid: 108, parent: 100, argv: "claude --resume a", env: []string{ourMark()}, group: host.group(102)},
	)
	host.mustPass()
	if got, want := told(), seat+killedOne+"`last` (pid 107, holding 0.6 GB)"+rerunOne; got != want {
		t.Fatalf("told %q\nwant %q", got, want)
	}
	host.end(108)

	// So does a chat that is gone.
	host.memory(chatA, 900, 4)
	host.start(running{pid: 106, parent: 1, argv: "left", megabytes: 600, group: host.group(102)})
	host.mustPass()
	host.log.Reset()
	host.end(100, 102, 105, 106)
	host.memory(chatA, 0, 5)
	host.mustPass()
	silent()
	want := "pfm internal chat-memory: chat that ended (" + chatA + "): " + killedOne + "`left` (pid 106, holding 0.6 GB)" + rerunOne + "\n"
	if got := host.log.String(); got != want {
		t.Fatalf("log = %q\nwant  %q", got, want)
	}
}

// What the message door answers, in crosschat's own fields, and whether the chat has the message.
func TestAQueuedMessageIsNotADeliveredOne(t *testing.T) {
	for _, tc := range []struct {
		row, want string
		waits     bool
	}{
		{`{"to":"a","delivery":"delivered"}`, "<nil>", false},
		{
			`{"to":"a","delivery":"queued","reason":"the receiver is running and has not picked it up yet"}`,
			"the message waits in crosschat: queued to a: the receiver is running and has not picked it up yet",
			true,
		},
		{`{"to":"a","delivery":"failed","reason":"no route"}`, "not delivered: not delivered to a: no route", false},
	} {
		result, err := chatrouter.CallResult([]byte(tc.row))
		if err != nil {
			t.Fatal(err)
		}
		got := deliveryFault(result)
		if fmt.Sprint(got) != tc.want || errors.Is(got, errWaits) != tc.waits {
			t.Errorf("%s = %v, want %s", tc.row, got, tc.want)
		}
	}
}

func TestTargetNamesEachKindOfChat(t *testing.T) {
	for _, tc := range []struct {
		chat chat
		want string
	}{
		{chat{seat: "s", environ: map[string]string{"CROSSCHAT_CHAT": "a"}}, "seat:s"},
		{chat{tmux: true, environ: map[string]string{"CROSSCHAT_CHAT": "a", "TMUX": "/tmp/cc-1,7,0", "TMUX_PANE": "%2"}}, "tmux:/tmp/cc-1:%2"},
		// A turn without a terminal inherits the pane of the chat that started it.
		{chat{environ: map[string]string{"CROSSCHAT_CHAT": "a", "TMUX": "/tmp/cc-1,7,0", "TMUX_PANE": "%2"}}, "a"},
		{chat{environ: map[string]string{"CROSSCHAT_CHAT": "a"}}, "a"},
		{chat{}, ""},
	} {
		if got := addressOf(&tc.chat); got != tc.want {
			t.Errorf("target(%+v) = %q, want %q", tc.chat, got, tc.want)
		}
	}
}

func TestWordsCutALongCommandAndALongList(t *testing.T) {
	long := []string{"run\n" + strings.Repeat("é", 300)}
	dead := losses{unnamed: 2}
	for pid := range 6 {
		dead.named = append(dead.named, job{processKey: processKey{pid: pid + 1}, argv: long, bytes: 3 << 29})
	}
	var named []string
	for pid := range 5 {
		named = append(named, fmt.Sprintf("`run %s` (pid %d, holding 1.5 GB)", strings.Repeat("é", 196), pid+1))
	}
	want := killedMany + strings.Join(
		named,
		", ",
	) + ", 1 more, 2 that pfm could not name, gone before it was seen" + rerunMany
	if got := killNotice(dead, 1<<30, ""); got != want {
		t.Fatalf("words = %q\nwant    %q", got, want)
	}
}

// A restart, or an update, loses neither a message that did not arrive nor a kill made while nothing looked.
func TestARestartLosesNoKill(t *testing.T) {
	host := killHost(t)
	state := host.path("state/chat-memory.json")
	host.keeper.State = state
	host.refuse = errors.New("the chat is busy")
	host.end(103)
	host.memory(chatA, 900, 1)
	replaced := func() (bool, error) { return true, nil }
	if code := host.keeper.run(context.Background(), false, replaced); code != 75 {
		t.Fatalf("run = %d, want 75", code)
	}
	const seat = "seat:seat-a "
	if got, _ := testwait.Receive(t, "the refused message", host.messages); got != seat+killedOne+workerDied+rerunOne {
		t.Fatalf("told %q", got)
	}
	if info, err := os.Stat(state); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state = %v, %v, want a file only its owner reads", info, err)
	}

	host.refuse = nil
	host.end(104)
	host.memory(chatA, 300, 2) // killed while no Keeper ran
	host.clock.Advance(tellInterval)
	host.keeper = host.newKeeper(1)
	host.keeper.State = state
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if code := host.keeper.run(ended, false, func() (bool, error) { return false, nil }); code != 0 {
		t.Fatalf("an ended run = %d, want 0", code)
	}
	const failed = "the message after the restart"
	if got, _ := testwait.Receive(t, failed, host.messages); got != seat+killedOne+workerDied+rerunOne {
		t.Fatalf("told %q", got)
	}
	host.clock.Advance(tellInterval)
	host.mustPass()
	want := seat + killedOne + unnamed + rerunOne
	if got, _ := testwait.Receive(t, "the kill made while nothing looked", host.messages); got != want {
		t.Fatalf("told %q\nwant %q", got, want)
	}
}
