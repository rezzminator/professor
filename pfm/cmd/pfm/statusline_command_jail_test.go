//go:build jail

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A served tick costs a process start, so it is answered before the packages
// pfm is built from start (cachedline's package comment). The test binary links
// them all, and is what runs here as `pfm internal statusline`.
func TestTheTickIsAnsweredBeforeTheHeavyPackagesStart(t *testing.T) {
	home, sid := t.TempDir(), t.TempDir()
	t.Setenv(paths.EnvHome, home)
	t.Setenv(paths.EnvSIDDir, sid)
	const input, output = `{"session_id":"chat","model":{"id":"m"},"effort":{"level":"high"}}`, "cached \x1b[0m\n"
	dir, err := cachedline.Dir(filepath.Join(home, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	files := cachedline.FilesOf(dir, cachedline.Key([]byte(input), paths.OSEnv{}))
	for path, body := range map[string]string{
		filepath.Join(dir, cachedline.PruneStamp): "",
		cachedline.SessionRecordPath(sid, "chat"): `{"level":"high","model":"m"}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := files.WriteLine(cachedline.Line{V: cachedline.Version, Output: output, FinishedAt: 1}); err != nil {
		t.Fatal(err)
	}
	lock, free, err := filelock.Take("test lock", files.Lock)
	if err != nil || !free {
		t.Fatalf("hold the worker's lock: free %t, err %v", free, err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			t.Error(err)
		}
	}()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const own = "init github.com/rezzminator/professor/pfm/internal/"
	started := func(args ...string) (string, map[string]bool) {
		t.Helper()
		command := exec.Command(executable, args...)
		command.Env = append(os.Environ(), "GODEBUG=inittrace=1")
		command.Stdin = strings.NewReader(input)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		if err := command.Run(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stderr.String())
		}
		packages := map[string]bool{}
		for line := range strings.Lines(stderr.String()) {
			if name, found := strings.CutPrefix(line, own); found {
				packages[strings.Fields(name)[0]] = true
			}
		}
		return stdout.String(), packages
	}
	_, all := started("-test.run=^$")
	got, ticked := started("internal", "statusline")
	if got != output {
		t.Fatalf("tick printed %q, want %q", got, output)
	}
	for _, name := range []string{"config", "claudelaunch", "statusline", "tokens"} {
		if !all[name] {
			t.Errorf("%s does not start in a whole run: name a package that does, of %v", name, all)
		}
		if ticked[name] {
			t.Errorf("%s started before the tick was answered", name)
		}
	}
}
