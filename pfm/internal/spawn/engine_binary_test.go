package spawn

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestEngineBinaryIsAbsolute pins what the seat host demands of a recipe: the engine word as the absolute path it
// runs, or the lookup's own error.
func TestEngineBinaryIsAbsolute(t *testing.T) {
	home := t.TempDir()
	claude := filepath.Join(home, "tools", "claude-real")
	if err := os.MkdirAll(filepath.Dir(claude), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(claude, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	notFound := errors.New("no such engine")
	for _, test := range []struct {
		name, engine, word, found string
		lookup                    error
		want                      string
	}{
		{name: "Claude", engine: string(pfmengine.Claude), word: claude, want: claude},
		{name: "Codex", engine: string(pfmengine.Codex), word: "codex", found: "/tools/codex", want: "/tools/codex"},
		{name: "missing", engine: string(pfmengine.Codex), word: "codex", lookup: notFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &deps.FakeRunner{}
			fake.ScriptLookPath(test.word, test.found, test.lookup)
			request := HerdrRequest{Runner: fake}
			request.Paths.Home = home
			request.Seat.Engine = test.engine
			request.Run.Binary = test.word
			got, err := request.EngineBinary()
			if got != test.want || !errors.Is(err, test.lookup) {
				t.Fatalf("EngineBinary() = %q, %v; want %q, %v", got, err, test.want, test.lookup)
			}
		})
	}
	if _, err := (HerdrRequest{}).EngineBinary(); err == nil {
		t.Fatal("an unnamed engine resolved to a binary")
	}
}
