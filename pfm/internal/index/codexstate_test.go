package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/store"
)

type codexStateThread struct {
	ID               string
	RolloutPath      string
	CWD              string
	Title            string
	FirstUserMessage string
	Name             string
	// Source is threads.source, the entry point Codex was started through. It
	// defaults to "cli", the interactive terminal front end.
	Source       string
	ThreadSource string
	HistoryMode  string
	CreatedAt    int64
	UpdatedAt    int64
	TokensUsed   int64
	Archived     bool
}

// buildCodexState writes a scratch Codex state store using the real schema
// captured from a live 0.146.1 store.
func buildCodexState(t *testing.T, path string, threads ...codexStateThread) {
	t.Helper()

	schema, err := os.ReadFile(testdataPath(t, "codex-state-schema.sql"))
	must(t, err)
	execCodexState(t, path, string(schema))
	for i := range threads {
		thread := &threads[i]
		historyMode := thread.HistoryMode
		if historyMode == "" {
			historyMode = "legacy"
		}
		archived := 0
		if thread.Archived {
			archived = 1
		}
		var name any
		if thread.Name != "" {
			name = thread.Name
		}
		source := thread.Source
		if source == "" {
			source = "cli"
		}
		execCodexState(t, path, `
INSERT INTO threads (
  id, rollout_path, created_at, updated_at, source, model_provider, cwd,
  title, sandbox_policy, approval_mode, tokens_used, archived,
  first_user_message, preview, thread_source, recency_at, history_mode, name
) VALUES (?, ?, ?, ?, ?, 'openai', ?, ?, 'workspace-write', 'on-request',
  ?, ?, ?, '', ?, ?, ?, ?)`,
			thread.ID,
			thread.RolloutPath,
			thread.CreatedAt,
			thread.UpdatedAt,
			source,
			thread.CWD,
			thread.Title,
			thread.TokensUsed,
			archived,
			thread.FirstUserMessage,
			thread.ThreadSource,
			thread.UpdatedAt,
			historyMode,
			name,
		)
	}
}

func execCodexState(t *testing.T, path, statement string, args ...any) {
	t.Helper()
	database, err := sqlitedb.OpenReadWrite(path, sqlitedb.StoreBusyTimeout)
	must(t, err)
	defer closeAndReport(t, database)
	if _, err := database.Exec(statement, args...); err != nil {
		t.Fatalf("run %q on %s: %v", statement, path, err)
	}
}

// metaLine is a rollout's session_meta line; promptLine one user prompt.
func metaLine(id, cwd string) string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"thread_source":"user","cwd":%q}}`, id, cwd)
}

func promptLine(text string) string {
	return fmt.Sprintf(`{"type":"response_item","payload":{"type":"message","role":"user",`+
		`"content":[{"type":"input_text","text":%q}]}}`, text)
}

// jailCodexPaths points every root the indexer reads under root.
func jailCodexPaths(t *testing.T, root string) string {
	t.Helper()
	codexHome := filepath.Join(root, "codex")
	for name, value := range map[string]string{
		"TMUX_TMPDIR": "t", paths.EnvCacheDB: "state/pfm-cache.db", paths.EnvStateDB: "cc/pfm.db",
		paths.EnvSIDDir: "sid", paths.EnvClaudeRoots: "claude", paths.EnvTmuxDir: "tmux", paths.EnvHome: "home",
	} {
		t.Setenv(name, filepath.Join(root, value))
	}
	t.Setenv(paths.EnvCodexHome, codexHome)
	return codexHome
}

type codexStateFixture struct {
	codexHome       string
	statePath       string
	fileRolloutPath string
}

func setupCodexStateFixture(t *testing.T) codexStateFixture {
	t.Helper()
	codexHome := jailCodexPaths(t, t.TempDir())
	sessions := filepath.Join(codexHome, "sessions", "2026", "01", "01")
	rollout := func(second, id string) string {
		return filepath.Join(sessions, "rollout-2026-01-01T00-00-"+second+"-"+id+".jsonl")
	}
	fileRollout := rollout("00", "file-thread")
	writeLines(t, fileRollout, metaLine("file-thread", "/work/kept"),
		promptLine("kept first prompt"), promptLine("kept second prompt"))
	// The rollout file alone looks like a top-level chat; only the state store
	// knows Codex spawned it as a subagent.
	writeLines(t, rollout("02", "killed-subagent"),
		`{"type":"session_meta","payload":{"id":"killed-subagent","cwd":"/work/kept"}}`, promptLine("delegated work"))
	writeLines(t, filepath.Join(codexHome, "session_index.jsonl"),
		`{"id":"file-thread","thread_name":"SESSION INDEX NAME"}`,
		`{"id":"legacy-named","thread_name":"ONLY IN SESSION INDEX"}`)
	statePath := filepath.Join(codexHome, "state_5.sqlite")
	buildCodexState(t, statePath,
		codexStateThread{
			ID: "file-thread", RolloutPath: fileRollout, CWD: "/work/kept", Title: "kept first prompt",
			FirstUserMessage: "kept first prompt", Name: "STORE NAME", ThreadSource: "user",
			CreatedAt: 100, UpdatedAt: 200, TokensUsed: 10,
		},
		codexStateThread{
			ID: "store-only", RolloutPath: rollout("01", "store-only"), CWD: "/work/paginated",
			FirstUserMessage: "paginated first prompt", Name: "PAGINATED NAME", ThreadSource: "user",
			HistoryMode: "paginated", CreatedAt: 300, UpdatedAt: 400, TokensUsed: 99,
		},
		codexStateThread{
			ID: "killed-subagent", RolloutPath: rollout("02", "killed-subagent"), CWD: "/work/kept",
			Title: "delegated work", ThreadSource: "subagent", CreatedAt: 150, UpdatedAt: 150,
		},
	)
	return codexStateFixture{codexHome: codexHome, statePath: statePath, fileRolloutPath: fileRollout}
}

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

// codexRun is an indexed store over whatever roots the fixture jailed.
type codexRun struct {
	t        *testing.T
	database *store.Store
	indexer  *Indexer
}

// indexedCodex opens the index over the jailed roots and runs its first pass.
func indexedCodex(t *testing.T) (codexRun, Counters) {
	t.Helper()
	database := openIndexStore(t)
	t.Cleanup(func() { _ = database.Close() })
	indexer, err := New(database)
	must(t, err)
	run := codexRun{t: t, database: database, indexer: indexer}
	return run, run.index()
}

func (r codexRun) index() Counters {
	r.t.Helper()
	counters, err := r.indexer.Run(context.Background(), Options{})
	must(r.t, err)
	return counters
}

func (r codexRun) rollout(id string) store.Rollout {
	r.t.Helper()
	rollout, found, err := r.database.Rollout(context.Background(), id)
	if err != nil || !found {
		r.t.Fatalf("Rollout(%s) found = %v, error = %v", id, found, err)
	}
	return rollout
}

func (r codexRun) name(id, want string) {
	r.t.Helper()
	names, err := r.database.CxNames(context.Background())
	must(r.t, err)
	if names[id] != want {
		r.t.Fatalf("%s name = %q, want %q", id, names[id], want)
	}
}

// rows composes the Codex rows, by ID, and fails unless there are exactly count.
func (r codexRun) rows(count int) map[string]compose.Row {
	r.t.Helper()
	rows := codexRows(r.t, r.database)
	if len(rows) != count {
		r.t.Fatalf("composed Codex rows = %#v, want %d", rows, count)
	}
	byID := map[string]compose.Row{}
	for index := range rows {
		byID[rows[index].ID] = rows[index]
	}
	return byID
}

func codexRows(t *testing.T, database *store.Store) []compose.Row {
	t.Helper()
	ctx := context.Background()
	rollouts, err := database.Rollouts(ctx)
	must(t, err)
	names, err := database.CxNames(ctx)
	must(t, err)
	killed, err := database.KilledChats(ctx)
	must(t, err)
	output := compose.Compose(compose.Input{
		Rollouts: rollouts, CxNames: names, Killed: killed, Options: compose.Options{View: compose.AllView},
	})
	codex := make([]compose.Row, 0, len(output.Rows))
	for index := range output.Rows {
		if row := &output.Rows[index]; row.Kind == compose.ResumeCodex {
			codex = append(codex, *row)
		}
	}
	return codex
}

// The Codex state store decides which conversations exist: one that never
// wrote a rollout file is listed exactly once under its store name, one that
// did keeps its file-derived size while the store still names it, and a
// subagent the rollout file cannot self-identify stays out of the list.
func TestCodexStateStoreDrivesListingAndNames(t *testing.T) {
	setupCodexStateFixture(t)
	run, counters := indexedCodex(t)
	if counters.CodexThreads != 2 || counters.CodexRowsCreated != 1 {
		t.Fatalf("initial counters = %+v, want two listed threads and one store-only row", counters)
	}
	storeOnly := run.rollout("store-only")
	if storeOnly.Size != 0 || storeOnly.PromptCount != 1 || !storeOnly.UserThread ||
		storeOnly.CWD != "/work/paginated" || storeOnly.LineageRoot != "store-only" ||
		storeOnly.FirstPrompt != "paginated first prompt" || storeOnly.MTimeNS != 400*1_000_000_000 {
		t.Fatalf("store-only row = %#v", storeOnly)
	}
	if file := run.rollout("file-thread"); file.Size <= 0 || file.PromptCount != 2 || !file.UserThread {
		t.Fatalf("file-thread row = %#v, want file-derived size and prompts", file)
	}
	if run.rollout("killed-subagent").UserThread {
		t.Fatal("the state store classified killed-subagent as a subagent; it is still listed")
	}
	run.name("file-thread", "STORE NAME") // the state store outranks session_index
	run.name("store-only", "PAGINATED NAME")
	run.name("legacy-named", "ONLY IN SESSION INDEX") // session_index stays the fallback
	records, err := run.database.CxNameRecords(context.Background())
	must(t, err)
	// Tagged with its provenance, so a later dated rename can still outrank it.
	record := records["store-only"]
	if record.ThreadName != "PAGINATED NAME" || record.Source != store.CxNameSourceStore {
		t.Fatalf("store-only record = %#v, want the store name tagged %q", record, store.CxNameSourceStore)
	}
	rows := run.rows(2)
	row := rows["store-only"]
	if row.Name != "PAGINATED NAME" || row.Project != "paginated" || row.PromptCount != 1 {
		t.Fatalf("store-only composed row = %#v", row)
	}
	if row := rows["file-thread"]; row.Name != "STORE NAME" || row.PromptCount != 2 {
		t.Fatalf("file-thread composed row = %#v", row)
	}
	if warm := run.index(); warm.RowsTouched != 0 || warm.Deleted != 0 {
		t.Fatalf("warm counters = %+v, want an idempotent pass", warm)
	}
}

// Codex keeps no rename clock in threads.name, so the dated, append-only
// session_index.jsonl is what proves which name is current.
func TestCodexSessionIndexRenames(t *testing.T) {
	// The 2026-08-11 shape: Codex 0.147 writes a rename to session_index.jsonl alone and leaves
	// threads.name empty. The LAST entry wins, and a nameless store row must not blank it.
	t.Run("the last rename wins over a nameless store row", func(t *testing.T) {
		fixture := setupCodexStateFixture(t)
		buildNameless := `INSERT INTO threads (id, rollout_path, created_at, updated_at, source, model_provider, cwd,
  title, sandbox_policy, approval_mode, tokens_used, archived, first_user_message, preview, thread_source,
  recency_at, history_mode, name) VALUES ('resumed-thread', '', 500, 600, 'cli', 'openai', '/work/resumed',
  '', 'workspace-write', 'on-request', 7, 0, 'verify the dispatch claim', '', 'user', 600, 'paginated', NULL)`
		execCodexState(t, fixture.statePath, buildNameless)
		renameInIndex(t, fixture, "resumed-thread", "AWCX", "2026-08-10T23:19:20.801437897Z")
		renameInIndex(t, fixture, "resumed-thread", "AWD", "2026-08-10T23:27:52.914145697Z")
		run, _ := indexedCodex(t)
		run.name("resumed-thread", "AWD")
		if row := run.rows(3)["resumed-thread"]; row.Name != "AWD" {
			t.Fatalf("resumed-thread row = %#v, want the session_index name", row)
		}
	})
	// THE BUG: a non-empty, stale store name must lose to a dated session_index rename.
	t.Run("a dated rename beats a stale store name", func(t *testing.T) {
		fixture := setupCodexStateFixture(t)
		renameInIndex(t, fixture, "file-thread", "FRESH RENAME", "2026-08-10T23:27:52.914145697Z")
		run, _ := indexedCodex(t)
		run.name("file-thread", "FRESH RENAME")
		if row := run.rows(2)["file-thread"]; row.Name != "FRESH RENAME" {
			t.Fatalf("file-thread row = %#v, want the dated session_index rename", row)
		}
	})
}

func renameInIndex(t *testing.T, fixture codexStateFixture, id, name, at string) {
	t.Helper()
	appendJSONLine(t, filepath.Join(fixture.codexHome, "session_index.jsonl"),
		map[string]any{"id": id, "thread_name": name, "updated_at": at})
}

// A rename inside Codex reaches the picker, and archiving a conversation
// there retires the row the store alone was holding up.
func TestCodexStateRenameAndArchivePropagate(t *testing.T) {
	fixture := setupCodexStateFixture(t)
	run, _ := indexedCodex(t)
	execCodexState(t, fixture.statePath, "UPDATE threads SET name = 'RENAMED IN CODEX' WHERE id = 'store-only'")
	if renamed := run.index(); renamed.RowsTouched != 1 {
		t.Fatalf("rename counters = %+v, want one name row touched", renamed)
	}
	run.name("store-only", "RENAMED IN CODEX")
	execCodexState(t, fixture.statePath, "UPDATE threads SET archived = 1 WHERE id = 'store-only'")
	if archived := run.index(); archived.Deleted != 1 || archived.CodexThreads != 1 {
		t.Fatalf("archive counters = %+v, want the store-only row retired", archived)
	}
	if _, found, err := run.database.Rollout(context.Background(), "store-only"); err != nil || found {
		t.Fatalf("archived Rollout() found = %v, error = %v; want false, nil", found, err)
	}
	if _, listed := run.rows(1)["file-thread"]; !listed {
		t.Fatal("file-thread left the listing with the archived thread")
	}
}

// The store's row is a placeholder for a file that may still arrive: when the
// rollout file finally appears the parsed file replaces the derived values
// instead of stacking on top of them.
func TestCodexStateRowYieldsToTheRolloutFileWhenItArrives(t *testing.T) {
	setupCodexStateFixture(t)
	run, _ := indexedCodex(t)
	writeLines(t, run.rollout("store-only").Path, metaLine("store-only", "/work/paginated"),
		promptLine("paginated first prompt"), promptLine("paginated second prompt"))
	if arrived := run.index(); arrived.FullParsed != 1 || arrived.DeltaParsed != 0 {
		t.Fatalf("post-arrival counters = %+v, want a full parse of the new file", arrived)
	}
	if parsed := run.rollout("store-only"); parsed.PromptCount != 2 || parsed.Size <= 0 || !parsed.UserThread {
		t.Fatalf("store-only row after its file arrived = %#v", parsed)
	}
	run.rows(2) // the conversation is still listed once
}

// A conversation the state store still vouches for keeps its row when its
// rollout file is deleted, instead of vanishing with the file.
func TestCodexStateKeepsThreadWhoseRolloutFileIsDeleted(t *testing.T) {
	fixture := setupCodexStateFixture(t)
	run, _ := indexedCodex(t)
	must(t, os.Remove(fixture.fileRolloutPath))
	run.index()
	if kept := run.rollout("file-thread"); !kept.UserThread || kept.PromptCount != 2 {
		t.Fatalf("file-thread row after file deletion = %#v", kept)
	}
	run.rows(2)
}

// buildThreads writes one rollout per thread, its lines from lines, and the
// state store holding them all.
func buildThreads(t *testing.T, day string, lines func(codexStateThread) []string, threads ...codexStateThread) {
	t.Helper()
	codexHome := jailCodexPaths(t, t.TempDir())
	sessions := filepath.Join(codexHome, "sessions", "2026", "08", day)
	for index := range threads {
		thread := &threads[index]
		thread.ThreadSource, thread.CreatedAt = "user", int64(100+index)
		thread.UpdatedAt = thread.CreatedAt
		thread.RolloutPath = filepath.Join(sessions,
			fmt.Sprintf("rollout-2026-08-%sT00-00-0%d-%s.jsonl", day, index, thread.ID))
		writeLines(t, thread.RolloutPath, lines(*thread)...)
	}
	buildCodexState(t, filepath.Join(codexHome, "state_5.sqlite"), threads...)
}

// setupMachineSpawnedFixture builds four conversations identical on every column the fleet
// used to classify by (user thread, unarchived, one prompt), so only the entry point and the
// owner's rename tell them apart: two `codex exec` verify twins with the same first prompt, an
// exec worktree agent, an interactive chat, and an exec thread adopted by renaming it.
func setupMachineSpawnedFixture(t *testing.T) {
	t.Helper()
	thread := func(id, cwd, source, title, prompt string) codexStateThread {
		return codexStateThread{ID: id, CWD: cwd, Source: source, Title: title, FirstUserMessage: prompt}
	}
	const twin = "Trace one planned API field through directly evidenced repos"
	const plan = "Return the fixed portable-effect plan"
	buildThreads(t, "10", func(thread codexStateThread) []string {
		return []string{
			fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"source":%q,"thread_source":"user","cwd":%q}}`,
				thread.ID, thread.Source, thread.CWD),
			promptLine(thread.FirstUserMessage),
		}
	},
		thread("verify-twin-a", "/work/cross-workflow", "exec", twin, twin),
		thread("verify-twin-b", "/work/cross-workflow", "exec", twin, twin),
		thread("agent-worktree", "/work/cross-workflow-agent-vhxIa3", "exec", plan, plan),
		thread("real-chat", "/work/proja", "cli", "help me with the picker", "help me with the picker"),
		thread("adopted-exec", "/work/proja", "exec", "AWCX", "[verify] you are an INDEPENDENT VERIFIER"),
	)
}

// THE TWIN REGRESSION. Verify twins listed as two of the owner's own chats, so
// hiding one left its sibling in the picker. They are background work; a row
// indexed before that classification is repaired by the next ordinary pass.
func TestMachineSpawnedCodexThreadsAreBackground(t *testing.T) {
	setupMachineSpawnedFixture(t)
	run, _ := indexedCodex(t)
	for id, want := range map[string]bool{
		"verify-twin-a": true, "verify-twin-b": true, "agent-worktree": true,
		"real-chat": false, "adopted-exec": false,
	} {
		rollout := run.rollout(id)
		if rollout.IsBG != want {
			t.Fatalf("Rollout(%q).IsBG = %t, want %t", id, rollout.IsBG, want)
		}
		if !rollout.UserThread || rollout.Size <= 0 || rollout.PromptCount <= 0 {
			t.Fatalf("Rollout(%q) = %#v; the fixture must differ ONLY in is_bg", id, rollout)
		}
	}
	wantListed(t, run.database, "adopted-exec", "real-chat")
	run.rows(5) // all kept in the all view, merely suppressed

	stale := run.rollout("verify-twin-a")
	stale.IsBG = false
	must(t, run.database.UpsertRollout(context.Background(), stale))
	if repair := run.index(); repair.FullParsed != 0 || repair.DeltaParsed != 0 {
		t.Fatalf("repair counters = %+v, want no file reparsed", repair)
	}
	if repaired := run.rollout("verify-twin-a"); !repaired.IsBG {
		t.Fatalf("repaired row = %#v, want is_bg set", repaired)
	}
}

// THE BUG. A header-only rollout (Codex >=0.146.1 paginated threads) has nonzero
// Size and no prompts, so the state store's content evidence never reached it and
// the chat was suppressed. The enrichment must neither smuggle background work
// into the owner's chats nor manufacture a prompt for an empty spawn.
func TestHeaderOnlyRolloutIsEnrichedFromTheStateStore(t *testing.T) {
	thread := func(id, source string, tokens int64) codexStateThread {
		return codexStateThread{ID: id, CWD: "/work/paginated", Source: source, TokensUsed: tokens}
	}
	buildThreads(t, "12", func(thread codexStateThread) []string {
		return []string{metaLine(thread.ID, thread.CWD)}
	}, thread("real-paginated", "cli", 500), thread("exec-paginated", "exec", 500), thread("empty-spawn", "cli", 0))
	run, _ := indexedCodex(t)
	if row := run.rollout("real-paginated"); row.Size <= 0 || row.PromptCount == 0 {
		t.Fatalf("real-paginated row = %#v, want a size and a prompt from tokens_used=500", row)
	}
	if row := run.rollout("exec-paginated"); !row.IsBG {
		t.Fatalf("exec-paginated row = %#v, want is_bg", row)
	}
	if row := run.rollout("empty-spawn"); row.PromptCount != 0 {
		t.Fatalf("empty-spawn row = %#v, want prompt_count to stay 0", row)
	}
	wantListed(t, run.database, "real-paginated")
	run.rows(3)
}

func wantListed(t *testing.T, database *store.Store, ids ...string) {
	t.Helper()
	if listed := defaultCodexIDs(t, database); !reflect.DeepEqual(listed, ids) {
		t.Fatalf("default Codex listing = %v, want %v", listed, ids)
	}
}

// defaultCodexIDs answers the visibility question twice — through the cached
// SQL candidate query and through compose — and fails if they disagree, which
// is how a chat comes back on the rescan after the cached first frame dropped
// it.
func defaultCodexIDs(t *testing.T, database *store.Store) []string {
	t.Helper()
	ctx := context.Background()
	view, err := database.DefaultCandidates(ctx)
	must(t, err)
	cached := make([]string, 0, len(view.Rollouts))
	for index := range view.Rollouts {
		cached = append(cached, view.Rollouts[index].LineageRoot)
	}
	sort.Strings(cached)
	rollouts, err := database.Rollouts(ctx)
	must(t, err)
	output := compose.Compose(compose.Input{Rollouts: rollouts, Options: compose.Options{View: compose.DefaultView}})
	composed := make([]string, 0, len(output.Rows))
	for index := range output.Rows {
		if row := &output.Rows[index]; row.Kind == compose.ResumeCodex {
			composed = append(composed, row.ID)
		}
	}
	sort.Strings(composed)
	if !reflect.DeepEqual(cached, composed) {
		t.Fatalf("cached view.Rollouts %v and compose %v disagree about the default listing", cached, composed)
	}
	return composed
}
