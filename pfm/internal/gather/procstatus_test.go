package gather

import (
	"fmt"
	"testing"
)

func TestParseProcessStatus(t *testing.T) {
	const who = "Name:\ttmux: server\nUid:\t1000\t1200\t1300\t1400\n"
	named := ProcessIdentity{EffectiveUID: 1200, Command: "tmux: server"}
	dead := named
	dead.Zombie = true
	for _, test := range []struct {
		name, status string
		identity     ProcessIdentity
		threads      int
		err          string
	}{
		{"running", who + "State:\tS (sleeping)\nThreads:\t4\n", named, 4, "<nil>"},
		{"no thread count", who, named, -1, "<nil>"},
		{"zombie", who + "State:\tZ (zombie)\nThreads:\t1\n", dead, 1, "<nil>"},
		{"first thread ended, others run", who + "State:\tZ (zombie)\nThreads:\t2\n", named, 2, "<nil>"},
		{"zombie without a count", who + "State:\tX (dead)\n", ProcessIdentity{}, 0, "read process identity for pid 43 from status: missing Threads field"},
		{"missing name", "Uid:\t1000\t1200\t1300\t1400\n", ProcessIdentity{}, 0, "read process identity for pid 43 from status: missing Name field"},
		{"missing uid", "Name:\tpfm\n", ProcessIdentity{}, 0, "read process identity for pid 43 from status: missing Uid field"},
		{"short uid", "Name:\tpfm\nUid:\t1000\n", ProcessIdentity{}, 0, "parse effective uid for pid 43 from status: malformed Uid field"},
		{"invalid uid", "Name:\tpfm\nUid:\t1000\tnope\n", ProcessIdentity{}, 0, "parse effective uid for pid 43 from status: strconv.ParseUint: parsing \"nope\": invalid syntax"},
		{"invalid threads", who + "Threads:\tmany\n", ProcessIdentity{}, 0, "parse thread count for pid 43 from status: strconv.Atoi: parsing \"many\": invalid syntax"},
	} {
		identity, threads, err := parseProcessStatus(43, "status", test.status)
		if identity != test.identity || threads != test.threads || fmt.Sprint(err) != test.err {
			t.Errorf(
				"%s = %+v, %d threads, %v; want %+v, %d, %s",
				test.name,
				identity,
				threads,
				err,
				test.identity,
				test.threads,
				test.err,
			)
		}
	}
}
