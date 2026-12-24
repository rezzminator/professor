package mcpserv

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The marker follows whether an install still moves the server: held in
// process, dropped by a failed hand-over, held again by the next that works,
// and never held by a server that forwards or has ended.
func TestMovableMarkerFollowsTheHandover(t *testing.T) {
	probeClock(t)
	refused, moved := newHandoverChild("refused", "eof", nil), newHandoverChild("moved", "result", nil)
	runner := &handoverRunner{children: []*handoverChildScript{refused, moved}}
	handover, _, warnings, binary := newTestHandover(t, runner)
	held := func(step string, want bool) {
		t.Helper()
		if got := handover.marker.file != nil; got != want {
			t.Fatalf("%s: marker held %t, want %t; warnings %q", step, got, want, warnings.String())
		}
	}
	handover.carry([]byte(handoverTestInitialize))
	held("before the server serves in process", false)
	release := StdioOptions{Home: t.TempDir(), moving: handover}.holdWhileMovable(warnings)
	held("serving in process", true)
	installHandoverBuild(t, binary, "refused build")
	handover.carry([]byte(handoverTestCall))
	held("after a failed hand-over", false)
	installHandoverBuild(t, binary, "working build, longer")
	if !handover.carry([]byte(handoverTestCallAgain)) {
		t.Fatalf("second install did not move the server; warnings %q", warnings.String())
	}
	held("after a hand-over that worked", true)
	release()
	held("after the server ended", false)
	handover.closeInput()
	if err := handover.finish(); err != nil {
		t.Fatal(err)
	}

	// Held from the start, then handed over: the one marker stays the same.
	runner = &handoverRunner{children: []*handoverChildScript{newHandoverChild("straight", "result", nil)}}
	handover, _, warnings, binary = newTestHandover(t, runner)
	handover.carry([]byte(handoverTestInitialize))
	release = StdioOptions{Home: t.TempDir(), moving: handover}.holdWhileMovable(warnings)
	first := handover.marker.file
	held("serving in process from the start", true)
	installHandoverBuild(t, binary, "working build, longer")
	if !handover.carry([]byte(handoverTestCall)) {
		t.Fatalf("the install did not move the server; warnings %q", warnings.String())
	}
	if handover.marker.file != first {
		t.Fatalf("the hand-over took a second marker over the one held; warnings %q", warnings.String())
	}
	release()
	held("after the moved server ended", false)
	handover.closeInput()
	if err := handover.finish(); err != nil {
		t.Fatal(err)
	}
}

// Only a server an install moves holds the marker: the installed pfm a
// hand-over started does, one nothing moves does not, and a marker that cannot
// be opened leaves the chat its tools.
func TestRunStdioMarksAnInProcessServerOnlyWhenAnInstallMovesIt(t *testing.T) {
	probeClock(t)
	for _, tc := range []struct {
		name                          string
		handedOver, blocked, wantMark bool
	}{
		{name: "started by a hand-over", handedOver: true, wantMark: true},
		{name: "nothing moves it"},
		{name: "marker cannot be opened", handedOver: true, blocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			if tc.blocked {
				if err := os.WriteFile(home, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			output, warnings := &handoverOutput{}, &handoverOutput{}
			input, client := io.Pipe()
			returned := make(chan error, 1)
			professor := stdioTestProfessor(t, stdioTestService("local", io.Discard))
			go func() {
				returned <- professor.RunStdio(context.Background(), input, output,
					StdioOptions{Home: home, Warnings: warnings, HandedOver: tc.handedOver})
			}()
			if _, err := client.Write([]byte(handoverTestInitialize)); err != nil {
				t.Fatal(err)
			}
			waitHandover(t, "the initialize answer", func() bool { return strings.Contains(output.String(), `"id":1`) })
			marker := filepath.Join(home, ".local", "state", "pfm", "mcp-proxy-compatible")
			if _, err := os.Stat(marker); (err == nil) != tc.wantMark {
				t.Errorf("marker %s stat = %v, want present %t; warnings %q", marker, err, tc.wantMark, warnings)
			}
			if warned := strings.Contains(
				warnings.String(),
				"mark this server as one an install moves: ",
			); warned != tc.blocked {
				t.Errorf("warnings %q name an unheld marker %t, want %t", warnings, warned, tc.blocked)
			}
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}
			if err, _ := testwait.Receive(t, "RunStdio to return after its input ended", returned); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The mark a hand-over leaves in the environment is this process's alone: a
// chat it launches must arm its own hand-over.
func TestOwnHandoverConsumesTheHandoverMark(t *testing.T) {
	t.Setenv(paths.EnvMCPHandoverChild, "1")
	runner := &handoverRunner{startErr: errors.New("never started")}
	var stderr strings.Builder
	own, handedOver := OwnHandover(handoverTestArgs, runner, &stderr)
	if own != nil || !handedOver || stderr.String() != "" {
		t.Fatalf(
			"handed-over server = %+v, %t, stderr %q; want no hand-over of its own",
			own,
			handedOver,
			stderr.String(),
		)
	}
	own, handedOver = OwnHandover(handoverTestArgs, runner, &stderr)
	if own == nil || handedOver || stderr.String() != "" {
		t.Fatalf(
			"server started below it = %+v, %t, stderr %q; want its own hand-over",
			own,
			handedOver,
			stderr.String(),
		)
	}
}
