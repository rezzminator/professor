package archive

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestArchiveFindsAClaudeTranscriptBehindASymlinkedProject: the lookup is
// transcript.FindSessions, so a project directory that is a symlink is read
// like any other (INTENDED: it used to be skipped as no directory).
func TestArchiveFindsAClaudeTranscriptBehindASymlinkedProject(t *testing.T) {
	values := archiveJail(t)
	const id = "22222222-2222-4222-8222-222222222222"
	elsewhere := filepath.Join(t.TempDir(), "-work-linked")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, id+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(values.Roots[pfmengine.Claude][0], "-work-linked")
	if err := os.Symlink(elsewhere, project); err != nil {
		t.Fatal(err)
	}
	runner, err := New(Dependencies{Paths: values, Kills: &fakeKills{}, Proc: emptyProc{}})
	if err != nil {
		t.Fatal(err)
	}
	if path, err := runner.findClaudeTranscript(id); err != nil || path != filepath.Join(project, id+".jsonl") {
		t.Fatalf("findClaudeTranscript = %q, %v; want the transcript behind the linked project", path, err)
	}
}

// An omp chat is found by its engine, and by its session alone when its kill names none; a chat of another engine
// is never looked for there.
func TestFindTranscriptOfAnOMPChat(t *testing.T) {
	const id = "019f0000-0000-7000-8000-00000000000a"
	values := archiveJail(t)
	root := filepath.Join(values.Home, ".omp", "agent")
	values.Roots[pfmengine.OMP] = []string{root}
	source := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(`{"type":"session","id":"`+id+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner, err := New(Dependencies{Paths: values, Kills: &fakeKills{}, Proc: emptyProc{}})
	if err != nil {
		t.Fatal(err)
	}
	const absent = "019f0000-0000-7000-8000-0000000000ff"
	for _, test := range []struct {
		chat   KilledChat
		path   string
		engine pfmengine.ID
	}{
		{KilledChat{ID: id, Engine: pfmengine.OMP}, source, pfmengine.OMP},
		{KilledChat{ID: id}, source, pfmengine.OMP},
		{KilledChat{ID: id, Engine: pfmengine.Claude}, "", ""},
		{KilledChat{ID: absent, Engine: pfmengine.OMP}, "", pfmengine.OMP},
	} {
		path, engine, err := runner.findTranscript(test.chat)
		if err != nil || path != test.path || engine != test.engine {
			t.Errorf("findTranscript(%+v) = %q, %q, %v; want %+v", test.chat, path, engine, err, test)
		}
	}
}

// An omp folder that cannot be read hides no other engine's chat from a kill that names no engine, and is told
// when none holds it.
func TestFindTranscriptPastAnUnreadableOMPFolder(t *testing.T) {
	const held, absent = "22222222-2222-4222-8222-222222222222", "22222222-2222-4222-8222-2222222222ff"
	values := archiveJail(t)
	root := filepath.Join(values.Home, ".omp", "agent")
	values.Roots[pfmengine.OMP] = []string{root}
	writeFile(t, filepath.Join(root, "sessions"), "not a directory\n")
	source := filepath.Join(values.Roots[pfmengine.Claude][0], "-p", held+".jsonl")
	writeFile(t, source, "{}\n")
	runner, err := New(Dependencies{Paths: values, Kills: &fakeKills{}, Proc: emptyProc{}})
	if err != nil {
		t.Fatal(err)
	}
	if path, engine, err := runner.findTranscript(KilledChat{ID: held}); err != nil || path != source ||
		engine != pfmengine.Claude {
		t.Errorf("a Claude chat = %q, %q, %v; want %q", path, engine, err, source)
	}
	for _, engine := range []pfmengine.ID{"", pfmengine.OMP} {
		if path, _, err := runner.findTranscript(KilledChat{ID: absent, Engine: engine}); path != "" ||
			!errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("a chat no engine holds, kill of %q = %q, %v; want omp's read error", engine, path, err)
		}
	}
}
