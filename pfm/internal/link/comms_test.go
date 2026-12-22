package link

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestChatCommsCoversEveryMachineAndNamesTheUnreadOnes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	values := paths.Values{StateDB: filepath.Join(t.TempDir(), "shared.db")}
	links := config.LinkConfig{Self: "mac", Links: map[string]config.Link{
		"devbox": {Host: "devbox", PFM: "/opt/pfm", Self: "devbox", Protocol: 1},
		"pi":     {Host: "pi.lan", PFM: "/usr/bin/pfm", Self: "pi", Protocol: 1},
	}}
	state := fleetdb.OpenSharedState(context.Background(), values)
	for _, event := range []fleetdb.CommsEvent{
		{
			AtNS: now.Add(-25 * time.Hour).UnixNano(), Kind: fleetdb.KindCall,
			SenderUUID: "019f0000-0000-7000-8000-000000000001", Target: "old", Message: "too old",
		},
		{
			AtNS: now.Add(-time.Hour).UnixNano(), Kind: fleetdb.KindCall, SenderSession: "cc-1",
			SenderLabel: "(unnamed)", SenderUUID: "019f0000-0000-7000-8000-000000000002",
			Target: "builder", ReceiverSocket: "cc-2", ReceiverPane: "%0", Message: "ship it",
		},
	} {
		if err := state.RecordComms(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	remote, err := json.Marshal(map[string]any{
		"protocol": 1, "version": "0.103.0", "self": "devbox",
		"stdout": `{"messages":[{"machine":"own","at":"2030-01-02T03:04:05Z","kind":"call",` +
			`"from":{"id":"019f0000-0000-7000-8000-000000000003","name":"scout","session":"cc-3"},` +
			`"to":{"target":"builder","socket":"cc-4","pane":"%1"},"message":"done"}],"failures":[]}` + "\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := &deps.FakeRunner{}
	var commands []string
	var mutex sync.Mutex
	runner.Handle([]string{"ssh"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		host, command := call.Argv[len(call.Argv)-2], call.Argv[len(call.Argv)-1]
		mutex.Lock()
		defer mutex.Unlock()
		if host == "pi.lan" {
			return deps.RunResult{
				ExitCode: 255,
				Stderr:   []byte("ssh: connect to host pi.lan port 22: Connection refused\n"),
			}, nil
		}
		commands = append(commands, command)
		return deps.RunResult{Stdout: remote}, nil
	})

	var stdout, stderr bytes.Buffer
	code := Comms([]string{"--all", "--since", "24h", "--json"}, &stdout, &stderr,
		clock.NewFake(now), links, values, runner)
	want := `{"messages":[{"machine":"devbox","at":"2030-01-02T03:04:05Z","kind":"call",` +
		`"from":{"id":"019f0000-0000-7000-8000-000000000003","name":"scout","session":"cc-3"},` +
		`"to":{"target":"builder","socket":"cc-4","pane":"%1"},"message":"done"},` +
		`{"machine":"mac","at":"` + now.Add(-time.Hour).Format(time.RFC3339Nano) + `","kind":"call",` +
		`"from":{"id":"019f0000-0000-7000-8000-000000000002","name":"","session":"cc-1"},` +
		`"to":{"target":"builder","socket":"cc-2","pane":"%0"},"message":"ship it"}],` +
		`"failures":[{"machine":"pi","error":"pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)"}]}` + "\n"
	if code != 1 || stdout.String() != want {
		t.Fatalf("comms = %d\nstdout %q\nstderr %q\nwant 1\nstdout %q", code, stdout.String(), stderr.String(), want)
	}
	// The link is asked for its own ledger over the same window.
	if len(commands) != 1 || !strings.HasSuffix(commands[0], "'chat' 'comms' '--since' '24h0m0s' '--json'") {
		t.Fatalf("ssh commands = %q", commands)
	}
}
