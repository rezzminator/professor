package testjail

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// envCrosschatBin is chatrouter.EnvBin, spelled here because testjail sits below it.
const envCrosschatBin = "CROSSCHAT_BIN"

const crosschatDoctor = "doctor"

// defaultCrosschatBin is what installDefaultCrosschat wrote.
var defaultCrosschatBin string

// defaultCrosschatDoctor is a healthy crosschat's doctor, the one verb a jailed pfm runs unasked.
const defaultCrosschatDoctor = `[{"status":"ok","check":"binary","text":"crosschat 9.0.0-testjail"}]`

// installDefaultCrosschat writes a healthy crosschat into dir and points CROSSCHAT_BIN at it for the
// whole package process, as installDefaultEngineSync does for engine-sync.
func installDefaultCrosschat(dir string) error {
	binary := filepath.Join(dir, "crosschat")
	script := "#!/bin/sh\n[ \"$1\" = doctor ] || exit 1\necho '" + defaultCrosschatDoctor + "'\n"
	if err := WriteExecutable(binary, []byte(script), 0o755); err != nil {
		return fmt.Errorf("write the default crosschat fake %s: %w", binary, err)
	}
	if err := os.Setenv(envCrosschatBin, binary); err != nil {
		return fmt.Errorf("set %s to %s: %w", envCrosschatBin, binary, err)
	}
	defaultCrosschatBin = binary
	deps.ServeUnitNet(binary, defaultCrosschatPlayer{}) // takes effect in an armed unit binary only
	return nil
}

// ScriptCrosschatDoctor has fake answer the default crosschat's doctor as a healthy one.
func ScriptCrosschatDoctor(fake *deps.FakeRunner) {
	fake.Script(
		[]string{defaultCrosschatBin, crosschatDoctor, "--json"},
		deps.RunResult{Stdout: []byte(defaultCrosschatDoctor + "\n")},
		nil,
	)
}

// defaultCrosschatPlayer answers as the script does, where the unit net starts no process.
type defaultCrosschatPlayer struct{ defaultEngineSyncPlayer }

func (defaultCrosschatPlayer) Run(_ context.Context, argv []string, _ deps.RunOptions) (deps.RunResult, error) {
	if !slices.Equal(argv[1:], []string{crosschatDoctor, "--json"}) {
		return deps.RunResult{ExitCode: 1}, nil
	}
	return deps.RunResult{Stdout: []byte(defaultCrosschatDoctor + "\n")}, nil
}
