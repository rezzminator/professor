package servicemanager

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// Each call to the user manager is one busctl command line, exactly.
func TestScopeCalls(t *testing.T) {
	const call = "busctl --user call org.freedesktop.systemd1 /org/freedesktop/systemd1 org.freedesktop.systemd1.Manager "
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		ask  func(Runner) Answer
		want string
	}{
		{"start", func(runner Runner) Answer {
			return StartScope(ctx, runner, "a.scope", []int{7, 8},
				TextProperty("Slice", "b.slice"), NumberProperty("MemoryMax", math.MaxUint64))
		}, "StartTransientUnit ssa(sv)a(sa(sv)) a.scope fail 4 Delegate b true PIDs au 2 7 8 Slice s b.slice " +
			"MemoryMax t 18446744073709551615 0"},
		{"attach", func(runner Runner) Answer {
			return AttachToScope(ctx, runner, "a.scope", "", []int{7})
		}, "AttachProcessesToUnit ssau a.scope  1 7"},
		{"attach below", func(runner Runner) Answer {
			return AttachToScope(ctx, runner, "a.scope", "/jobs", []int{7, 8})
		}, "AttachProcessesToUnit ssau a.scope /jobs 2 7 8"},
		{"set", func(runner Runner) Answer {
			return SetUnitProperties(ctx, runner, "b.slice", NumberProperty("CPUWeight", 1000))
		}, "SetUnitProperties sba(sv) b.slice true 1 CPUWeight t 1000"},
	} {
		runner := &scriptedRunner{replies: map[string][]reply{"--user": {exited(1, "Call failed: no")}}}
		answer := tc.ask(runner)
		if got := strings.Join(runner.calls, "|"); got != call+tc.want {
			t.Errorf("%s ran %q, want %q", tc.name, got, call+tc.want)
		}
		if err := answer.Err(); err == nil || err.Error() != "busctl exited 1: Call failed: no" {
			t.Errorf("%s Err = %v, want busctl's own words", tc.name, err)
		}
	}
	if got, want := UserManagerGroup(1000), "/user.slice/user-1000.slice/user@1000.service"; got != want {
		t.Errorf("UserManagerGroup = %q, want %q", got, want)
	}
}

func TestLingers(t *testing.T) {
	const command = "loginctl show-user 1000 --property=Linger --value"
	said := func(text string) reply { return reply{result: deps.RunResult{Stdout: []byte(text)}} }
	for _, tc := range []struct {
		name  string
		reply reply
		want  bool
		err   string
	}{
		{"on", said("yes\n"), true, ""},
		{"off", said("no\n"), false, ""},
		{"empty answer", said(""), false, command + " answered \"\", neither yes nor no"},
		{
			"refused", exited(1, "User ID 1000 is not logged in or lingering"), false,
			command + ": loginctl exited 1: User ID 1000 is not logged in or lingering",
		},
	} {
		runner := &scriptedRunner{replies: map[string][]reply{"show-user": {tc.reply}}}
		got, err := Lingers(context.Background(), runner, 1000)
		text := ""
		if err != nil {
			text = err.Error()
		}
		if got != tc.want || text != tc.err || strings.Join(runner.calls, "|") != command {
			t.Errorf("%s: Lingers = %t, %q (ran %q), want %t, %q", tc.name, got, text, runner.calls, tc.want, tc.err)
		}
	}
}
