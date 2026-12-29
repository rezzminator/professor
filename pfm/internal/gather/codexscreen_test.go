package gather

import (
	"reflect"
	"testing"
)

// A chat on crosschat's own server is two codex processes in one pane, the server holding the thread and
// the screen naming what it resumed: one row, the server's. A screen whose server is gone keeps its own.
func TestDetectCodexThreadsCountsAScreenAndItsServerOnce(t *testing.T) {
	const resumed = "019ff700-0000-7000-8000-000000000001"
	socket := "unix:///s/codex/crosschat-7.sock"
	server := []string{"/usr/bin/codex", "app-server", "--listen", socket}
	screen := []string{"/usr/bin/codex", "--remote", socket, "resume", resumed}
	for _, test := range []struct {
		name      string
		processes map[int]fakeProcess
		want      int
	}{
		{"server and screen", map[int]fakeProcess{
			100: {stat: ProcStat{ParentPID: 1}},
			400: {cmdline: server, stat: ProcStat{ParentPID: 100}},
			401: {cmdline: screen, stat: ProcStat{ParentPID: 100}},
		}, 400},
		{"a screen alone", map[int]fakeProcess{
			100: {stat: ProcStat{ParentPID: 1}},
			401: {cmdline: screen, stat: ProcStat{ParentPID: 100}},
		}, 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := DetectCodex(&fakeProcFS{processes: test.processes}, t.TempDir(),
				[]ProbePane{{Socket: "cx-1-2-3", PaneID: "%4", PID: 100}})
			if err != nil {
				t.Fatalf("DetectCodex() error = %v", err)
			}
			want := []LiveCodex{{PID: test.want, PanePID: 100, Socket: "cx-1-2-3", PaneID: "%4", ThreadID: resumed}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("DetectCodex() = %#v, want %#v", got, want)
			}
		})
	}
}

// The seat of a chat on its own app server is found from the server's side too: its chain goes on into the
// screen's, the child of the seat's host. With no screen on the socket the chain is left as it is.
func TestThroughCodexScreen(t *testing.T) {
	socket := "unix:///s/codex/crosschat-7.sock"
	processes := map[int]fakeProcess{
		100: {stat: ProcStat{ParentPID: 1}}, // the pane's shell
		200: {stat: ProcStat{ParentPID: 100}},
		300: {cmdline: []string{"/usr/bin/codex", "app-server", "--listen", socket}, stat: ProcStat{ParentPID: 200}},
		400: {cmdline: []string{"pfm", "internal", "seat-host"}, stat: ProcStat{ParentPID: 200}},
		500: {cmdline: []string{"codex", "--remote", socket}, stat: ProcStat{ParentPID: 400}},
	}
	chain := []int{300, 200, 100}
	proc := &fakeProcFS{processes: processes}
	want := []int{300, 200, 100, 500, 400, 200, 100}
	if got := ThroughCodexScreen(proc, chain); !reflect.DeepEqual(got, want) {
		t.Fatalf("ThroughCodexScreen(%v) = %v, want %v", chain, got, want)
	}
	delete(processes, 500)
	if got := ThroughCodexScreen(proc, chain); !reflect.DeepEqual(got, chain) {
		t.Fatalf("ThroughCodexScreen(%v) with no screen = %v, want it unchanged", chain, got)
	}
}
