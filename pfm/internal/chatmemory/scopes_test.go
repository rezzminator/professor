package chatmemory

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A changed limit reaches the scopes there are, a chat's that ended too; no limit lifts it from all.
func TestLimitFollowsTheConfig(t *testing.T) {
	host := newHost(t, 24, herdrChat(100, "a")...)
	path := host.path("config.json")
	host.keeper.Runtime.Config.Path = path
	limits := func(unit string) string { return host.limits(unit) + ", " + host.limits(unit+"/jobs") }
	const ended, foreign = "pfmchat-7-70.scope", "pfmchat-500-5000.scope"
	grouped := func(unit string) string { return manager + "/" + slice + "/" + unit }
	// What an ended chat left runs on in its scope; another install's chat, and what it started, is its own.
	host.start(running{pid: 8, parent: 1, argv: "left", env: []string{ourMark()}, group: grouped(ended)})
	other := []string{paths.EnvInstallMark + "=other"}
	host.start(running{pid: 500, parent: 1, argv: "/opt/pfm internal seat-host s", env: other, group: grouped(foreign)})
	host.start(
		running{pid: 501, parent: 500, argv: "job", env: []string{ourMark()}, score: 500, group: grouped(foreign)},
	)
	host.limited(foreign, "123", "max")
	host.limited(ended, "max", "max")
	host.write(scopeFiles("run-5.scope")+"/memory.max", "max\n")
	// All chats together weigh more than a service while the limit is on, and their own default with it off.
	host.write(scopeFiles("")+"cpu.weight", "100\n")
	weight := func() string { return host.read(scopeFiles("") + "cpu.weight") }
	const base = `{"version":2,"chat":{"memoryLimitGB":%s}}`
	for _, step := range []struct{ text, want, fault string }{
		{fmt.Sprintf(base, "24"), "28991029248 0, 25769803776 0", ""},
		{fmt.Sprintf(base, "1"), "2147483648 0, 1073741824 0", ""},
		{fmt.Sprintf(base, "0"), "2147483648 0, 1073741824 0", "keeping the limit of 1 GB: "},
		{fmt.Sprintf(base, "null"), "max max, max max", ""},
		{fmt.Sprintf(base, "2"), "3221225472 0, 2147483648 0", ""},
	} {
		host.write("config.json", step.text)
		_, err := host.pass()
		if step.fault == "" && err != nil ||
			step.fault != "" && (err == nil || !strings.HasPrefix(err.Error(), step.fault)) {
			t.Fatalf("%s: err = %v, want %q", step.text, err, step.fault)
		}
		if got := limits(chatA) + "|" + limits(ended); got != step.want+"|"+step.want {
			t.Fatalf("%s: limits = %s, want %s on both", step.text, got, step.want)
		}
		if want := map[bool]string{true: "100", false: "1000"}[step.want == "max max, max max"]; weight() != want {
			t.Fatalf("%s: the slice weighs %s, want %s", step.text, weight(), want)
		}
		if got := host.limits(foreign) + " " + host.score(501); got != "123 max 500" {
			t.Fatalf("%s: another install's scope = %s, want it untouched", step.text, got)
		}
		if want := map[bool]string{true: "0", false: "500"}[step.want == "max max, max max"]; host.score(103) != want {
			t.Fatalf("%s: a job's score = %s, want %s", step.text, host.score(103), want)
		}
	}
	if err := Lift(
		context.Background(),
		host.runner,
		host.groups,
		testUID,
		seatHome,
	); err != nil ||
		limits(chatA)+limits(ended) != "max max, max maxmax max, max max" {
		t.Fatalf("Lift = %v, limits %s", err, limits(chatA))
	}
	if got := weight(); got != "100" {
		t.Fatalf("after Lift the slice weighs %s, want 100", got)
	}
	if got := host.limits(foreign); got != "123 max" {
		t.Fatalf("Lift took another install's limit off: %s", got)
	}
	if other := host.read(scopeFiles("run-5.scope") + "/memory.max"); other != "max" {
		t.Fatalf("a scope that is no chat's was limited to %s", other)
	}
	removeAll(t, host.path("groups"))
	if err := Lift(context.Background(), host.runner, host.groups, testUID, seatHome); err != nil {
		t.Fatalf("Lift with nothing limited = %v", err)
	}
}
