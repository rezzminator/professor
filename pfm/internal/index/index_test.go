package index

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

func TestNewWithPathsUsesInjectedRoots(t *testing.T) {
	fixture := setupIndexFixture(t)
	t.Setenv(paths.EnvClaudeRoots, t.TempDir())
	t.Setenv(paths.EnvCodexHome, t.TempDir())
	database := openIndexStore(t)
	t.Cleanup(func() { _ = database.Close() })
	indexer, err := NewWithPaths(database, paths.Values{Roots: map[pfmengine.ID][]string{
		pfmengine.Claude: {fixture.claudeRoot}, pfmengine.Codex: {fixture.codexHome},
	}})
	must(t, err)
	counters := codexRun{t: t, database: database, indexer: indexer}.index()
	if counters.FilesSeen != 10 || counters.FullParsed != 10 {
		t.Fatalf("injected-root counters = %+v, want 10 files and 10 full parses", counters)
	}
}

func TestIndexerIteratesEveryConfiguredCodexHome(t *testing.T) {
	root := t.TempDir()
	codexHomes := []string{filepath.Join(root, "codex-1"), filepath.Join(root, "codex-2")}
	ids := []string{"codex-account-1", "codex-account-2"}
	for index, id := range ids {
		path := filepath.Join(codexHomes[index], "sessions", "2026", "08", "rollout-"+id+".jsonl")
		writeLines(t, path, promptLine(id))
	}
	database := openIndexStore(t)
	t.Cleanup(func() { _ = database.Close() })
	indexer, err := NewWithRoots(database, paths.Values{}, map[pfmengine.ID][]string{pfmengine.Codex: codexHomes})
	must(t, err)
	run := codexRun{t: t, database: database, indexer: indexer}
	if counters := run.index(); counters.FilesSeen != 2 || counters.FullParsed != 2 {
		t.Fatalf("multi-root counters=%+v, want both Codex rollouts parsed", counters)
	}
	for _, id := range ids {
		if rollout := run.rollout(id); rollout.FirstPrompt != id {
			t.Fatalf("Rollout(%q) first prompt = %q", id, rollout.FirstPrompt)
		}
	}
	warm := run.index()
	if warm.FilesSeen != 2 || warm.FilesSkipped != 2 || warm.FullParsed != 0 || warm.RowsTouched != 0 ||
		warm.BytesRead != 0 || warm.CxNamesReloaded {
		t.Fatalf("warm multi-root counters=%+v, want two skips and no work", warm)
	}
}

func (r codexRun) transcript(id string) store.Transcript {
	r.t.Helper()
	transcript, found, err := r.database.Transcript(context.Background(), id)
	if err != nil || !found {
		r.t.Fatalf("Transcript(%s) found = %v, error = %v", id, found, err)
	}
	return transcript
}

func (r codexRun) noTranscript(id string) {
	r.t.Helper()
	if _, found, err := r.database.Transcript(context.Background(), id); err != nil || found {
		r.t.Fatalf("Transcript(%s) found = %v, error = %v; want false, nil", id, found, err)
	}
}

// claudePrompt is one typed user record of a Claude transcript.
func claudePrompt(cwd, text string) map[string]any {
	return map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"content": text}}
}

func TestIndexGoldenAndIncrementalTransitions(t *testing.T) {
	fixture := setupIndexFixture(t)
	run, initial := indexedCodex(t)
	if initial.FilesSeen != 10 || initial.FullParsed != 10 || initial.FilesSkipped != 0 ||
		initial.DeltaParsed != 0 || initial.Deleted != 0 || !initial.CxNamesReloaded {
		t.Fatalf("initial counters = %+v, want 10 full files and cx_names reload", initial)
	}
	if initial.BytesRead <= 70<<10 {
		t.Fatalf("initial BytesRead = %d, want >70 KiB fixture coverage", initial.BytesRead)
	}
	golden, err := os.ReadFile(testdataPath(t, "golden", "index.tsv"))
	must(t, err)
	if got := dumpIndex(t, run.database, fixture.claudeRoot, fixture.codexHome); got != string(golden) {
		t.Fatalf("index.tsv mismatch\n--- got ---\n%s--- want ---\n%s", got, golden)
	}
	if large := run.transcript("large-line"); len(large.FirstPrompt) != 75<<10 || large.PromptCount != 1 {
		t.Fatalf("large-line prompt length/count = %d/%d, want %d/1",
			len(large.FirstPrompt), large.PromptCount, 75<<10)
	}
	run.noTranscript("ignored-memory") // behind a memory symlink
	run.noTranscript("ignored-deep")   // below the walk's maxdepth
	assertNoChangeCounters(t, run.index(), 10)

	alphaPath := filepath.Join(fixture.claudeRoot, "project-alpha", "alpha.jsonl")
	appended := 0
	for _, record := range []map[string]any{
		claudePrompt("/work/alpha", "Alpha appended"),
		{"type": "custom-title", "customTitle": "Manual alpha delta"},
		{"type": "ai-title", "aiTitle": "AI delta after manual"},
	} {
		appended += len(appendJSONLine(t, alphaPath, record))
	}
	assertSingleDelta(t, run.index(), 10, int64(appended))
	alpha := run.transcript("alpha")
	if alpha.PromptCount != 3 || alpha.LastPrompt != "Alpha appended" || alpha.AITitle != "AI delta after manual" ||
		naming.DisplayName(alpha.CustomTitle, alpha.AITitle, alpha.FirstPrompt) != "Manual alpha delta" {
		t.Fatalf("alpha after delta = %#v", alpha)
	}

	before := run.transcript("partial")
	if before.ParsedOffset >= before.Size || before.PromptCount != 1 {
		t.Fatalf("partial initial row = %#v, want unconsumed tail and one prompt", before)
	}
	suffix := []byte(" completed\"}}\n")
	appendBytes(t, fixture.partialPath, suffix)
	assertSingleDelta(t, run.index(), 10, before.Size-before.ParsedOffset+int64(len(suffix)))
	if after := run.transcript("partial"); after.PromptCount != 2 || after.LastPrompt != "Partial completed" {
		t.Fatalf("partial after completion = %#v", after)
	}

	codexAppend := appendJSONLine(t, fixture.userRolloutPath, json.RawMessage(promptLine("Codex appended")))
	assertSingleDelta(t, run.index(), 10, int64(len(codexAppend)))
	if rollout := run.rollout("cx-user"); rollout.PromptCount != 3 || rollout.FirstPrompt != "Codex first" {
		t.Fatalf("cx-user after delta = %#v", rollout)
	}

	shrunkPath := filepath.Join(fixture.claudeRoot, "project-beta", "shrunk.jsonl")
	rewriteJSONLines(t, shrunkPath, []any{claudePrompt("/work/rewritten", "New prompt")})
	must(t, os.Chtimes(shrunkPath, time.Unix(1, 0), time.Unix(1, 0)))
	if c := run.index(); c.FullParsed != 1 || c.DeltaParsed != 0 || c.FilesSkipped != 9 {
		t.Fatalf("shrunk counters = %+v, want one full reparse", c)
	}
	if shrunk := run.transcript("shrunk"); shrunk.PromptCount != 1 || shrunk.FirstPrompt != "New prompt" ||
		shrunk.CustomTitle != "" || shrunk.AITitle != "" {
		t.Fatalf("shrunk rewritten row = %#v", shrunk)
	}

	must(t, os.Remove(filepath.Join(fixture.claudeRoot, "project-beta", "junk.jsonl")))
	if c := run.index(); c.FilesSeen != 9 || c.FilesSkipped != 9 || c.Deleted != 1 || c.RowsTouched != 1 ||
		c.BytesRead != 0 {
		t.Fatalf("deleted counters = %+v", c)
	}
	run.noTranscript("junk")

	appendJSONLine(t, filepath.Join(fixture.codexHome, "session_index.jsonl"),
		map[string]any{"id": "cx-user", "thread_name": "Own newest name"})
	if c := run.index(); c.FilesSkipped != 9 || !c.CxNamesReloaded || c.FullParsed != 0 || c.DeltaParsed != 0 ||
		c.BytesRead <= 0 {
		t.Fatalf("cx_names counters = %+v", c)
	}
	run.name("cx-user", "Own newest name")
	assertNoChangeCounters(t, run.index(), 9)
}

// onDisk writes content to name in a fresh directory and describes the file as the walk would.
func onDisk(t *testing.T, id, name string, lines ...string) diskFile {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	writeLines(t, path, lines...)
	return statDisk(t, diskFile{ID: id, Path: path})
}

func statDisk(t *testing.T, file diskFile) diskFile {
	t.Helper()
	info, err := os.Stat(file.Path)
	must(t, err)
	file.Size, file.MTimeNS = info.Size(), info.ModTime().UnixNano()
	return file
}

func TestParseCodexSubagentMessagesNeverPromoteToUserThread(t *testing.T) {
	file := onDisk(t, "subagent-id", "rollout-2026-01-01T00-00-00-subagent-id.jsonl",
		`{"type":"session_meta","thread_source":"subagent","payload":{"id":"subagent-id","cwd":"/work/sub"}}`,
		promptLine("delegated task"))
	rollout, offset, err := parseCodexRolloutFile(context.Background(), file, 0, store.Rollout{})
	must(t, err)
	if rollout.UserThread || rollout.PromptCount != 1 {
		t.Fatalf("full subagent parse = %#v", rollout)
	}
	appendBytes(t, file.Path, []byte(promptLine("follow-up")+"\n"))
	rollout, _, err = parseCodexRolloutFile(context.Background(), statDisk(t, file), offset, rollout)
	must(t, err)
	if rollout.UserThread || rollout.PromptCount != 2 {
		t.Fatalf("delta subagent parse = %#v", rollout)
	}
}

func TestClaudeMetadataAppendDoesNotRefreshPromptActivity(t *testing.T) {
	const promptStamp = "2026-08-16T17:10:00.123Z"
	file := onDisk(
		t,
		"semantic-activity",
		"semantic-activity.jsonl",
		`{"type":"user","timestamp":"`+promptStamp+`","cwd":"/work/marketing","message":{"content":"Ship the campaign"}}`,
	)
	physical := time.Date(2026, 8, 23, 21, 8, 27, 0, time.UTC)
	must(t, os.Chtimes(file.Path, physical, physical))
	want, err := time.Parse(time.RFC3339Nano, promptStamp)
	must(t, err)
	transcript, offset, err := parseClaudeTranscriptFile(context.Background(), statDisk(t, file), 0, store.Transcript{})
	must(t, err)
	if transcript.ActivityNS != want.UnixNano() {
		t.Fatalf("full activity=%s, want last meaningful prompt %s (physical mtime %s)",
			time.Unix(0, transcript.ActivityNS).UTC(), want, physical)
	}
	appendBytes(t, file.Path, []byte(`{"type":"bridge-session","version":"1"}`+"\n"))
	must(t, os.Chtimes(file.Path, physical.Add(time.Hour), physical.Add(time.Hour)))
	transcript, _, err = parseClaudeTranscriptFile(context.Background(), statDisk(t, file), offset, transcript)
	must(t, err)
	if transcript.ActivityNS != want.UnixNano() {
		t.Fatalf("metadata-only delta changed prompt activity to %s, want %s",
			time.Unix(0, transcript.ActivityNS).UTC(), want)
	}
}

func TestCodexFilenameIdentityPreventsForkCollisionAndWarmReparse(t *testing.T) {
	codexHome := jailCodexPaths(t, t.TempDir())
	rollout := func(id string, lines ...string) {
		writeLines(t, filepath.Join(codexHome, "sessions", "2026", "01", "01",
			"rollout-2026-01-01T00-00-00-"+id+".jsonl"), lines...)
	}
	rollout("parent-id", metaLine("parent-id", "/work/parent"),
		`{"type":"event_msg","id":"event-parent","payload":{"type":"user_message","message":"parent prompt"}}`)
	rollout("fork-id",
		`{"type":"session_meta","payload":{"id":"fork-id","session_id":"parent-id","parent_thread_id":"parent-id",`+
			`"source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent-id"}}},"cwd":"/work/fork"}}`,
		`{"type":"event_msg","id":"parent-id","payload":{"type":"user_message","message":"delegated prompt"}}`)
	run, first := indexedCodex(t)
	if first.FullParsed != 2 || first.RowsTouched != 4 || !first.CxNamesReloaded {
		t.Fatalf("first collision pass = %+v", first)
	}
	rollouts, err := run.database.Rollouts(context.Background())
	must(t, err)
	if len(rollouts) != 2 || rollouts[0].ID != "fork-id" || rollouts[0].UserThread ||
		rollouts[1].ID != "parent-id" || !rollouts[1].UserThread {
		t.Fatalf("rollouts after collision pass = %#v", rollouts)
	}
	if second := run.index(); second.FilesSeen != 2 || second.FilesSkipped != 2 || second.FullParsed != 0 ||
		second.DeltaParsed != 0 || second.RowsTouched != 0 || second.BytesRead != 0 {
		t.Fatalf("warm collision pass = %+v", second)
	}
}

func TestSDKSpawnedSessionsIndexAsBackgroundAndReparseOnVersionBump(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "claude", "project-spawned")
	fixture, err := os.ReadFile(testdataPath(t, "sdk-spawned-session.jsonl"))
	must(t, err)
	must(t, os.MkdirAll(project, 0o700))
	must(t, os.WriteFile(filepath.Join(project, "sdk-spawned.jsonl"), fixture, 0o600))
	rewriteJSONLines(t, filepath.Join(project, "interactive.jsonl"), []any{
		map[string]any{
			"type":         "user",
			"cwd":          "/work/spawned",
			"promptSource": "typed",
			"entrypoint":   "cli",
			"origin": map[string]any{
				"kind": "human",
			},
			"message": map[string]any{"role": "user", "content": "Typed by a human"},
		},
	})
	jailCodexPaths(t, root)
	run, _ := indexedCodex(t)
	ctx := context.Background()
	spawned := run.transcript("sdk-spawned")
	if !spawned.IsBG || spawned.PromptCount != 1 {
		t.Fatalf("SDK-spawned row = %#v, want one background prompt", spawned)
	}
	if row := run.transcript("interactive"); row.IsBG || row.PromptCount != 1 {
		t.Fatalf("interactive row = %#v, want one foreground prompt", row)
	}

	// A row indexed before SDK detection existed carries is_bg=0 while its file
	// on disk is byte-identical, so only a parser version bump reparses it.
	stale := spawned
	stale.IsBG = false
	must(t, run.database.Batch(ctx, 1, func(tx *store.ImmediateTx, _, _ int) error {
		return tx.UpsertTranscript(ctx, stale)
	}))
	if warm := run.index(); warm.FilesSkipped != 2 || warm.FullParsed != 0 {
		t.Fatalf("warm counters = %+v, want both files skipped", warm)
	}
	if run.transcript("sdk-spawned").IsBG {
		t.Fatal("stale row was repaired without a parser version bump")
	}
	must(t, run.database.SetMeta(ctx, claudeParser.key, "0"))
	if bumped := run.index(); bumped.FullParsed != 2 || bumped.FilesSkipped != 0 {
		t.Fatalf("version bump counters = %+v, want a full reparse", bumped)
	}
	if repaired := run.transcript("sdk-spawned"); !repaired.IsBG {
		t.Fatalf("repaired row = %#v, want is_bg set", repaired)
	}
	// The generation is the parser's own; the key older builds compare keeps
	// the version they expect, so none of them reparses this index in turn.
	for key, want := range map[string]string{"claude_parser_generation": "6", "claude_parser_version": "5"} {
		stored, found, err := run.database.Meta(ctx, key)
		if err != nil || !found || stored != want {
			t.Fatalf("stored %s = %q found=%t err=%v, want %q", key, stored, found, err, want)
		}
	}
}

// sessionKind "bg" measures pane attachment, not who spawned the session, on the
// first record as on a later one.
func TestAttachmentMarkerAloneDoesNotFlagBackground(t *testing.T) {
	const attached = `{"type":"user","cwd":"/work","entrypoint":"cli","promptSource":"typed","message":{"content":"one"}}`
	const detached = `{"type":"user","cwd":"/work","sessionKind":"bg","entrypoint":"cli","promptSource":"typed",` +
		`"message":{"content":"two"}}`
	for name, lines := range map[string][]string{
		"the only record": {detached},
		"a later record":  {attached, detached},
	} {
		file := onDisk(t, "attached", "attached.jsonl", lines...)
		transcript, _, err := parseClaudeTranscriptFile(context.Background(), file, 0, store.Transcript{})
		must(t, err)
		if transcript.IsBG || transcript.PromptCount != int64(len(lines)) {
			t.Fatalf("%s: transcript = %#v, want is_bg=false", name, transcript)
		}
	}
}

func TestPriorityProjectPassUpdatesOnlyLaunchCWDThenFullPass(t *testing.T) {
	fixture := setupIndexFixture(t)
	run, _ := indexedCodex(t)
	ctx := context.Background()
	appendJSONLine(t, filepath.Join(fixture.claudeRoot, "project-alpha", "alpha.jsonl"),
		claudePrompt("/work/alpha", "priority alpha"))
	appendJSONLine(t, filepath.Join(fixture.claudeRoot, "project-beta", "shrunk.jsonl"),
		claudePrompt("/work/beta", "deferred beta"))
	priority, err := run.indexer.Run(ctx, Options{PriorityCWD: "/work/alpha", PriorityOnly: true})
	must(t, err)
	if priority.DeltaParsed != 1 || priority.RowsTouched != 1 || priority.Deleted != 0 || priority.CxNamesReloaded {
		t.Fatalf("priority counters = %+v", priority)
	}
	if alpha := run.transcript("alpha"); alpha.LastPrompt != "priority alpha" {
		t.Fatalf("priority alpha = %#v", alpha)
	}
	if beta := run.transcript("shrunk"); beta.LastPrompt == "deferred beta" {
		t.Fatalf("beta was updated during priority pass: %#v", beta)
	}
	full, err := run.indexer.Run(ctx, Options{PriorityCWD: "/work/alpha"})
	must(t, err)
	if full.DeltaParsed != 1 {
		t.Fatalf("full-after-priority counters = %+v", full)
	}
	if beta := run.transcript("shrunk"); beta.LastPrompt != "deferred beta" {
		t.Fatalf("full beta = %#v", beta)
	}
}

type indexFixture struct {
	claudeRoot      string
	codexHome       string
	partialPath     string
	userRolloutPath string
}

func setupIndexFixture(t *testing.T) indexFixture {
	t.Helper()

	root := t.TempDir()
	claudeRoot := filepath.Join(root, "claude-physical")
	codexHome := filepath.Join(root, "codex")
	copyTree(t, testdataPath(t, "claude-store"), claudeRoot)
	copyTree(t, testdataPath(t, "codex-store"), codexHome)

	largeLinePath := filepath.Join(claudeRoot, "project-alpha", "large-line.jsonl")
	rewriteJSONLines(t, largeLinePath, []any{
		map[string]any{
			"type": "user",
			"cwd":  "/work/large",
			"message": map[string]any{
				"content": strings.Repeat("L", 75<<10),
			},
		},
	})

	partialPath := filepath.Join(claudeRoot, "project-beta", "partial.jsonl")
	complete := []byte(`{"type":"user","cwd":"/work/partial","message":{"content":"Complete before partial"}}` + "\n")
	partial := []byte(`{"type":"user","cwd":"/work/partial","message":{"content":"Partial`)
	if err := os.WriteFile(partialPath, append(complete, partial...), 0o600); err != nil {
		t.Fatalf("write partial fixture: %v", err)
	}

	memoryTarget := filepath.Join(root, "memory-target")
	if err := os.MkdirAll(memoryTarget, 0o700); err != nil {
		t.Fatalf("create memory target: %v", err)
	}
	rewriteJSONLines(t, filepath.Join(memoryTarget, "ignored-memory.jsonl"), []any{
		map[string]any{"type": "user", "message": map[string]any{"content": "ignored"}},
	})
	if err := os.Symlink(
		memoryTarget,
		filepath.Join(claudeRoot, "project-alpha", "memory"),
	); err != nil {
		t.Fatalf("create memory symlink: %v", err)
	}
	rewriteJSONLines(
		t,
		filepath.Join(claudeRoot, "project-alpha", "deep", "ignored-deep.jsonl"),
		[]any{map[string]any{"type": "user", "message": map[string]any{"content": "ignored"}}},
	)

	jailCodexPaths(t, root)
	t.Setenv(paths.EnvClaudeRoots, claudeRoot)

	return indexFixture{
		claudeRoot:  claudeRoot,
		codexHome:   codexHome,
		partialPath: partialPath,
		userRolloutPath: filepath.Join(
			codexHome,
			"sessions",
			"2026",
			"01",
			"01",
			"rollout-2026-01-01T00-00-01-cx-user.jsonl",
		),
	}
}

func openIndexStore(t *testing.T) *store.Store {
	t.Helper()

	database, err := store.Open()
	must(t, err)
	return database
}

func assertNoChangeCounters(t *testing.T, counters Counters, files int) {
	t.Helper()
	if counters.FilesSeen != files ||
		counters.FilesSkipped != files ||
		counters.FullParsed != 0 ||
		counters.DeltaParsed != 0 ||
		counters.Deleted != 0 ||
		counters.RowsTouched != 0 ||
		counters.BytesRead != 0 ||
		counters.CxNamesReloaded {
		t.Fatalf("no-change counters = %+v, want %d skipped and zero touches", counters, files)
	}
}

func assertSingleDelta(t *testing.T, counters Counters, files int, bytesRead int64) {
	t.Helper()
	if counters.FilesSeen != files ||
		counters.FilesSkipped != files-1 ||
		counters.DeltaParsed != 1 ||
		counters.FullParsed != 0 ||
		counters.Deleted != 0 ||
		counters.RowsTouched != 1 ||
		counters.BytesRead != bytesRead ||
		counters.CxNamesReloaded {
		t.Fatalf(
			"single-delta counters = %+v, want %d skipped and %d bytes",
			counters,
			files-1,
			bytesRead,
		)
	}
}

func dumpIndex(t *testing.T, database *store.Store, claudeRoot, codexHome string) string {
	t.Helper()

	ctx := context.Background()
	transcripts, err := database.Transcripts(ctx)
	must(t, err)
	rollouts, err := database.Rollouts(ctx)
	must(t, err)
	names, err := database.CxNames(ctx)
	must(t, err)

	var output strings.Builder
	for i := range transcripts {
		transcript := &transcripts[i]
		fmt.Fprintf(
			&output,
			"T\t%s\t%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			transcript.UUID,
			fixtureRelativePath(transcript.Path, claudeRoot, "claude"),
			transcript.Size,
			transcript.ParsedOffset,
			transcript.CWD,
			transcript.CustomTitle,
			transcript.AITitle,
			goldenText(transcript.FirstPrompt),
			goldenText(transcript.LastPrompt),
			transcript.PromptCount,
			strconv.FormatBool(transcript.IsBG),
		)
	}
	for i := range rollouts {
		rollout := &rollouts[i]
		fmt.Fprintf(
			&output,
			"R\t%s\t%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			rollout.ID,
			fixtureRelativePath(rollout.Path, codexHome, "codex"),
			rollout.Size,
			rollout.ParsedOffset,
			rollout.CWD,
			strconv.FormatBool(rollout.UserThread),
			rollout.SessionID,
			rollout.ParentThread,
			goldenText(rollout.FirstPrompt),
			rollout.PromptCount,
			strconv.FormatBool(rollout.IsBG),
		)
	}
	nameIDs := make([]string, 0, len(names))
	for id := range names {
		nameIDs = append(nameIDs, id)
	}
	sort.Strings(nameIDs)
	for _, id := range nameIDs {
		fmt.Fprintf(&output, "N\t%s\t%s\n", id, names[id])
	}
	return output.String()
}

func fixtureRelativePath(path, root, prefix string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(filepath.Join(prefix, relative))
}

func goldenText(value string) string {
	if len(value) <= 120 {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("sha256:%s:%d", hex.EncodeToString(sum[:]), len(value))
}

func testdataPath(t *testing.T, elements ...string) string {
	t.Helper()
	parts := append([]string{"..", "..", "testdata"}, elements...)
	return filepath.Join(parts...)
}

func copyTree(t *testing.T, source, destination string) {
	t.Helper()

	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	})
	if err != nil {
		t.Fatalf("copy fixture tree %q: %v", source, err)
	}
}

func rewriteJSONLines(t *testing.T, path string, records []any) {
	t.Helper()
	lines := make([]string, 0, len(records))
	for _, record := range records {
		line, err := json.Marshal(record)
		must(t, err)
		lines = append(lines, string(line))
	}
	writeLines(t, path, lines...)
}

func appendJSONLine(t *testing.T, path string, record any) []byte {
	t.Helper()
	line, err := json.Marshal(record)
	must(t, err)
	line = append(line, '\n')
	appendBytes(t, path, line)
	return line
}

func appendBytes(t *testing.T, path string, content []byte) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = file.Write(content)
	must(t, errors.Join(err, file.Close()))
}
