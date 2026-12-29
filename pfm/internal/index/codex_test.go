package index

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// No Codex state DB exists here: old exec rollouts must classify themselves.
func setupCodexRolloutSourceFixture(t *testing.T) (*store.Store, *Indexer) {
	t.Helper()
	codexHome := t.TempDir()
	for _, fixture := range []struct {
		id   string
		meta string
	}{
		{"exec", `{"type":"session_meta","payload":{"source":"exec","originator":"codex_exec","thread_source":"user","cwd":"/work/app"}}`},
		{"exec-top-level", `{"type":"session_meta","source":"exec","originator":"codex_exec","thread_source":"user","cwd":"/work/app"}`},
		{"cli", `{"type":"session_meta","payload":{"source":"cli","originator":"codex_exec","thread_source":"user","cwd":"/work/app"}}`},
	} {
		writeLines(t, filepath.Join(codexHome, "sessions", "rollout-"+fixture.id+".jsonl"),
			fixture.meta, promptLine("review the changes"))
	}
	run := codexHomeRun(t, codexHome)
	return run.database, run.indexer
}

// codexHomeRun opens the index over one Codex home, no pass run yet.
func codexHomeRun(t *testing.T, codexHome string) codexRun {
	t.Helper()
	database := openIndexStore(t)
	t.Cleanup(func() { closeAndReport(t, database) })
	indexer, err := NewWithRoots(database, paths.Values{}, map[pfmengine.ID][]string{pfmengine.Codex: {codexHome}})
	must(t, err)
	return codexRun{t: t, database: database, indexer: indexer}
}

func TestCodexExecRolloutsWithoutStateAreBackground(t *testing.T) {
	database, indexer := setupCodexRolloutSourceFixture(t)
	run := codexRun{t: t, database: database, indexer: indexer}
	run.index()
	for _, id := range []string{"exec", "exec-top-level", "cli"} {
		rollout := run.rollout(id)
		if wantBG := id != "cli"; rollout.IsBG != wantBG {
			t.Errorf("Rollout(%q).IsBG = %t, want %t", id, rollout.IsBG, wantBG)
		}
		if !rollout.UserThread || rollout.PromptCount != 1 {
			t.Errorf("Rollout(%q) = %#v, want a user thread with one prompt", id, rollout)
		}
	}
	wantListed(t, database, "cli")
}

func TestCodexCachedExecRolloutsReclassifyOnUpgrade(t *testing.T) {
	database, indexer := setupCodexRolloutSourceFixture(t)
	run := codexRun{t: t, database: database, indexer: indexer}
	ctx := context.Background()
	run.index()
	// Recreate the previous parser's cached row, including its EOF offset.
	stale := run.rollout("exec")
	stale.IsBG = false
	must(t, database.UpsertRollout(ctx, stale))
	must(t, database.SetMeta(ctx, codexParser.key, "4"))
	run.index()
	repaired := run.rollout("exec")
	if !repaired.IsBG || repaired.PromptCount != stale.PromptCount || repaired.ParsedOffset != stale.ParsedOffset {
		t.Fatalf("cached exec after upgrade = %#v, want background with %d prompts at offset %d",
			repaired, stale.PromptCount, stale.ParsedOffset)
	}
	wantListed(t, database, "cli")
	if warm := run.index(); warm.FullParsed != 0 || warm.DeltaParsed != 0 || warm.FilesSkipped != 3 {
		t.Fatalf("warm counters = %+v, want unchanged files skipped", warm)
	}
}

// A rollout Codex compressed is indexed from its decompressed lines, by the id
// its name carries; beside a plain twin the plain file is the row.
func TestACompressedRolloutIsIndexedFromItsLines(t *testing.T) {
	codexHome := t.TempDir()
	day := filepath.Join(codexHome, "sessions", "2026", "09", "23")
	meta := `{"type":"session_meta","payload":{"source":"cli","thread_source":"user","cwd":"/work/app"}}`
	compress := func(path string) string {
		t.Helper()
		compressed, err := codexmeta.CompressRollout(path)
		must(t, err)
		return compressed
	}
	finished := filepath.Join(day, "rollout-2026-09-23T12-07-24-finished.jsonl")
	writeLines(t, finished, meta, promptLine("review the changes"))
	compressedPath := compress(finished)
	twin := filepath.Join(day, "rollout-2026-09-23T12-07-24-twin.jsonl")
	writeLines(t, twin, meta, promptLine("stale"))
	compress(twin)
	writeLines(t, twin, meta, promptLine("current"))

	run := codexHomeRun(t, codexHome)
	run.index()
	for _, want := range []struct{ id, path, prompt string }{
		{"finished", compressedPath, "review the changes"},
		{"twin", twin, "current"},
	} {
		rollout := run.rollout(want.id)
		if rollout.Path != want.path || rollout.FirstPrompt != want.prompt ||
			rollout.CWD != "/work/app" || !rollout.UserThread || rollout.PromptCount != 1 {
			t.Errorf("Rollout(%q) = %#v; want path %s, first prompt %q", want.id, rollout, want.path, want.prompt)
		}
	}
}

// TestCodexParseCountsLinesItCannotDecode: an undecodable line costs that
// line only; the rollout keeps its other prompts and the parse warns the
// count.
func TestCodexParseCountsLinesItCannotDecode(t *testing.T) {
	meta := `{"type":"session_meta","payload":{"source":"cli","thread_source":"user","cwd":"/work/app"}}`
	torn := `{"type":"response_item","payload":{"type":"message","role":"user"`
	kept := `{"type":"response_item","payload":{"type":"message","role":"user",` +
		`"content":[{"type":"input_text","text":"kept"}]}}`
	file := onDisk(t, "torn", "rollout-2026-09-23T12-07-24-torn.jsonl", meta, torn, kept)
	path := file.Path
	ctx, recorder := obs.Test(t)
	rollout, _, err := parseCodexRolloutFile(ctx, file, 0, store.Rollout{})
	must(t, err)
	if rollout.FirstPrompt != "kept" || rollout.PromptCount != 1 || rollout.CWD != "/work/app" {
		t.Fatalf("rollout = %#v, want the decodable lines kept", rollout)
	}
	if got := unparsedLineCounts(recorder, path); len(got) != 1 || got[0] != float64(1) {
		t.Fatalf("unparsed line warnings for %s = %v, want [1]", path, got)
	}
}
