//go:build jail

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/agentlauncher"
	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/crosschatsettings"
	"github.com/rezzminator/professor/pfm/internal/doctor"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/hostcheck"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestWiredIndexListOpenAndDoctor(t *testing.T) {
	root := jailTest(t)
	project := filepath.Join(root, "work", "project")
	transcriptDir := filepath.Join(root, "claude", "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(transcriptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const id = "11111111-1111-4111-8111-111111111111"
	content := `{"type":"user","cwd":` +
		strconv.Quote(project) +
		`,"message":{"content":"Wired prompt"}}` + "\n"
	if err := os.WriteFile(
		filepath.Join(transcriptDir, id+".jsonl"),
		[]byte(content),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"index", "--full"}, &stdout, &stderr); code != 0 {
		t.Fatalf("index code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "files=1") ||
		!strings.Contains(stdout.String(), "full=1") ||
		!strings.Contains(stdout.String(), "touched=2") {
		t.Fatalf("index stdout=%q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"ls", "--tsv"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\t"+id+"\t") ||
		!strings.Contains(stdout.String(), "resume-claude") {
		t.Fatalf("ls stdout=%q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	t.Run("open", func(t *testing.T) {
		serveCrosschat(t, showsChat(id, "tmux:"+filepath.Join(root, "tmux", "cc-1700000000-1-1")+":%0"))
		if code := run([]string{"chat", "open", id}, &stdout, &stderr); code != 0 {
			t.Fatalf("open code=%d stderr=%q", code, stderr.String())
		}
		if want := "TMUX= tmux -L 'cc-1700000000-1-1' attach -t '%0'\n"; stdout.String() != want {
			t.Fatalf("open stdout=%q, want %q", stdout.String(), want)
		}
	})
	stdout.Reset()
	stderr.Reset()
	testjail.PinClaudeAsk(t, filepath.Join(root, "home"))
	stageCrosschatWiring(t)
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 0 {
		t.Fatalf("doctor code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	links := fmt.Sprintf("account-links: ok (1 accounts × %d entries)", len(installer.StoreEntries))
	if !strings.Contains(stdout.String(), "doctor: clean") ||
		!strings.Contains(stdout.String(), "transcripts=1") ||
		!strings.Contains(stdout.String(), fmt.Sprintf("host-check: ok (%d checks)", len(hostcheck.Detectors()))) ||
		!strings.Contains(stdout.String(), links) {
		t.Fatalf("doctor stdout=%q", stdout.String())
	}
}

// stageCrosschatWiring leaves crosschat's settings and launchers as an install on this home's accounts does.
func stageCrosschatWiring(t *testing.T) {
	t.Helper()
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	part := crosschatsettings.PartOf(paths.OSEnv{}, runtime.Paths, runtime.Config, runtime.Config.ImplicitAccount())
	for name, path := range part.Launchers() {
		engine, err := pfmengine.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		launcher := chatrouter.EngineLauncher(agentlauncher.ExecTarget(runtime.Paths.Home), runtime.Config, engine)
		if err := atomicfile.Write(path, launcher, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := part.Sync(); err != nil {
		t.Fatal(err)
	}
}

func writeJailedCodexAuth(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(
		filepath.Join(root, "codex", "auth.json"),
		[]byte(`{"tokens":{"access_token":"fixture","account_id":"fixture"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
}

// Jail: doctor asks the real git for core.hooksPath over a hand-written .git directory; a git model would be the subject's own answer.
// An existing pre-push hook is inactive until Git is configured to use it.
func TestDoctorNamesAnExistingButUnwiredPrePushGate(t *testing.T) {
	savedProbe := doctor.PrePushGateProbeOverride
	doctor.PrePushGateProbeOverride = nil
	t.Cleanup(func() { doctor.PrePushGateProbeOverride = savedProbe })
	root := jailTest(t)
	testjail.PinClaudeAsk(t, filepath.Join(root, "home"))
	home := jailPaths(t).Home
	account := pfmconfig.DefaultAccountDir(home, 42)
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	testjail.StageGlobalAgents(t, home)
	dirs, files := storeLayout()
	testjail.StageAccountLinks(t, home, account, dirs, files)
	t.Setenv(paths.EnvClaudeRoots, filepath.Join(account, "projects"))
	repository := filepath.Join(root, "repository")
	if err := os.MkdirAll(filepath.Join(repository, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repository, ".githooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(repository, ".git", "config"),
		[]byte("[core]\n\trepositoryformatversion = 0\n\tbare = false\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(repository, ".git", "HEAD"),
		[]byte("ref: refs/heads/main\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"objects", filepath.Join("refs", "heads")} {
		if err := os.MkdirAll(filepath.Join(repository, ".git", directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := testjail.WriteExecutable(
		filepath.Join(repository, ".githooks", "pre-push"),
		[]byte("#!/bin/sh\nexit 0\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repository)
	stageCrosschatWiring(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 1 {
		t.Fatalf("doctor code=%d, want warning exit\nstdout=%s\nstderr=%s", code, stdout.String(), stderr.String())
	}
	want := "doctor: pre-push gate=UNWIRED expected=.githooks actual=(unset)"
	if !strings.Contains(stdout.String(), want) {
		t.Fatalf("doctor omitted %q:\n%s", want, stdout.String())
	}
	if err := os.WriteFile(
		filepath.Join(repository, ".git", "config"),
		[]byte("[core]\n\trepositoryformatversion = 0\n\tbare = false\n\thooksPath = .githooks\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 0 {
		t.Fatalf("armed doctor code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if want := "doctor: pre-push gate=armed core.hooksPath=.githooks"; !strings.Contains(stdout.String(), want) {
		t.Fatalf("armed doctor omitted %q:\n%s", want, stdout.String())
	}
	if err := os.Chmod(filepath.Join(repository, ".githooks", "pre-push"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 1 {
		t.Fatalf("broken-hook doctor code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if want := "doctor: pre-push gate=BROKEN core.hooksPath=.githooks"; !strings.Contains(stdout.String(), want) {
		t.Fatalf("broken-hook doctor omitted %q:\n%s", want, stdout.String())
	}
}
