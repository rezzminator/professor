//go:build jail

package link

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestProbeScriptRuns runs the probe script itself, under a login shell whose `command -v pfm`
// answers the bare word of a shell function.
func TestProbeScriptRuns(t *testing.T) {
	hello := `{"protocol":1,"version":"0.103.0-alpha","self":"devbox"}`
	rows := []struct {
		name     string
		stub     bool
		wantExit int
		wantOut  func(home string) string
		wantErr  string
	}{
		{
			name:    "falls back to the linked pfm",
			stub:    true,
			wantOut: func(home string) string { return "pfm-path " + home + "/.local/bin/pfm\n" + hello + "\n" },
		},
		{
			name:     "no pfm anywhere",
			wantExit: noPFMExit,
			wantOut:  func(string) string { return "" },
			wantErr:  "no pfm on the login shell's PATH\n",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			home := t.TempDir()
			shell := filepath.Join(home, "fakeshell")
			if err := testjail.WriteExecutable(shell, []byte("#!/bin/sh\necho pfm\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if row.stub {
				bin := filepath.Join(home, ".local", "bin")
				if err := os.MkdirAll(bin, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := testjail.WriteExecutable(
					filepath.Join(bin, "pfm"),
					[]byte("#!/bin/sh\necho '"+hello+"'\n"),
					0o755,
				); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("/bin/sh", "-c", probeScript)
			cmd.Env = []string{"HOME=" + home, "SHELL=" + shell, "PATH=/usr/bin:/bin"}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			exit := 0
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != row.wantExit || stdout.String() != row.wantOut(home) || stderr.String() != row.wantErr {
				t.Fatalf("probe = (exit %d, %q, %q), want (exit %d, %q, %q)",
					exit, stdout.String(), stderr.String(), row.wantExit, row.wantOut(home), row.wantErr)
			}
		})
	}
}
