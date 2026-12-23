package index

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestParserPassReparsesOnlyAnOlderIndex: an index last read by an older
// parser is reparsed, by one process at a time; one only an older build has
// stamped is read for its version under that build's key, and a newer build's
// index is left as it is.
func TestParserPassReparsesOnlyAnOlderIndex(t *testing.T) {
	parser := parserGeneration{key: "test_generation", current: 5, retiredKey: "test_version"}
	for _, test := range []struct {
		name               string
		generation, older  string
		elsewhere          bool // another process holds the reparse lock
		wantReparse, stamp bool
	}{
		{name: "an index no parser stamped", wantReparse: true, stamp: true},
		{name: "an older build's older version", older: "4", wantReparse: true, stamp: true},
		{name: "an older build's equal version", older: "5", stamp: true},
		{name: "an older build's newer version", older: "6", stamp: true},
		{name: "the generation before", generation: "4", older: "5", wantReparse: true, stamp: true},
		{name: "this generation", generation: "5", older: "4"},
		{name: "a newer generation", generation: "6", older: "5"},
		{name: "an unreadable generation", generation: "x", wantReparse: true, stamp: true},
		{name: "a reparse running elsewhere", generation: "4", elsewhere: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			testjail.DatabaseFiles(t, root)
			t.Setenv(paths.EnvCacheDB, filepath.Join(root, "pfm-cache.db"))
			t.Setenv(paths.EnvStateDB, filepath.Join(root, "shared.db"))
			database, err := store.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := database.Close(); err != nil {
					t.Error(err)
				}
			})
			for key, value := range map[string]string{parser.key: test.generation, parser.retiredKey: test.older} {
				if value == "" {
					continue
				}
				if err := database.SetMeta(t.Context(), key, value); err != nil {
					t.Fatal(err)
				}
			}
			if test.elsewhere {
				held, err := os.Create(database.Path() + "." + parser.key + ".lock")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = held.Close() })
				if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
					t.Fatal(err)
				}
			}
			pass, err := parser.begin(t.Context(), database)
			if err != nil {
				t.Fatal(err)
			}
			if err := pass.end(); err != nil {
				t.Fatal(err)
			}
			if pass.reparse != test.wantReparse || pass.stamp != test.stamp {
				t.Fatalf(
					"pass reparse=%t stamp=%t, want %t and %t",
					pass.reparse,
					pass.stamp,
					test.wantReparse,
					test.stamp,
				)
			}
		})
	}
}

// TestRunLeavesAnotherBuildsReparseAlone: a run under a newer build's
// generation neither lowers it nor reparses its rows, and one beside another
// process's reparse reads only what changed.
func TestRunLeavesAnotherBuildsReparseAlone(t *testing.T) {
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	claudeRoot := filepath.Join(root, "claude")
	for name, value := range map[string]string{
		paths.EnvCacheDB: "pfm-cache.db", paths.EnvStateDB: "shared.db", paths.EnvHome: "home",
		paths.EnvClaudeRoots: "claude", paths.EnvCodexHome: "codex", paths.EnvTmuxDir: "tmux", paths.EnvSIDDir: "sid",
	} {
		t.Setenv(name, filepath.Join(root, value))
	}
	for _, id := range []string{"one", "two"} {
		writeLines(t, filepath.Join(claudeRoot, "p", id+".jsonl"), `{"type":"user"}`)
	}
	database, ctx := openIndexStore(t), t.Context()
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	indexer, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}

	if err := database.SetMeta(ctx, claudeParser.key, "99"); err != nil {
		t.Fatal(err)
	}
	newer, err := indexer.Run(ctx, Options{})
	if err != nil || newer.FullParsed != 0 || newer.FilesSkipped != 2 {
		t.Fatalf("run under a newer generation: counters = %+v err=%v, want both files skipped", newer, err)
	}
	if stored, _, err := database.Meta(ctx, claudeParser.key); err != nil || stored != "99" {
		t.Fatalf("generation after an older build's run = %q err=%v, want 99", stored, err)
	}

	// While another process reparses a stale index, this one reads only what changed.
	if err := database.SetMeta(ctx, claudeParser.key, "0"); err != nil {
		t.Fatal(err)
	}
	other, err := claudeParser.begin(ctx, database)
	if err != nil || !other.reparse {
		t.Fatalf("first process: pass = %+v err=%v, want it to reparse", other, err)
	}
	waiting, err := indexer.Run(ctx, Options{})
	if err != nil || waiting.FullParsed != 0 || waiting.FilesSkipped != 2 {
		t.Fatalf("run beside a reparse: counters = %+v err=%v, want both files skipped", waiting, err)
	}
	// A grown file is parsed whole: continued from its older row, it could
	// replace the row the other process reparses.
	older, _, err := database.Transcript(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	older.CustomTitle = "an older parser's title"
	if err := database.UpsertTranscript(ctx, older); err != nil {
		t.Fatal(err)
	}
	writeLines(t, older.Path, `{"type":"user"}`, `{"type":"ai-title","aiTitle":"grown"}`)
	grown, err := indexer.Run(ctx, Options{})
	if err != nil || grown.FullParsed != 1 || grown.DeltaParsed != 0 || grown.FilesSkipped != 1 {
		t.Fatalf("grown file beside a reparse: counters = %+v err=%v, want it parsed whole", grown, err)
	}
	if row, _, err := database.Transcript(ctx, "one"); err != nil || row.CustomTitle != "" || row.AITitle != "grown" {
		t.Fatalf("grown row = %+v err=%v, want the whole parse's titles", row, err)
	}
	if stored, _, err := database.Meta(ctx, claudeParser.key); err != nil || stored != "0" {
		t.Fatalf("generation stamped beside a reparse = %q err=%v, want 0", stored, err)
	}
	if err := other.end(); err != nil {
		t.Fatal(err)
	}
	if last, err := indexer.Run(ctx, Options{}); err != nil || last.FullParsed != 2 {
		t.Fatalf("run after the reparse was dropped: counters = %+v err=%v, want a full reparse", last, err)
	}
}
