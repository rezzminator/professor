package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// TestClaudeTitleRecordsFollowTheSharedTitleRule: the index names a chat by
// transcript.TitleOf — the last title record of either kind whose own member
// is a non-empty name; an empty record or a name in the other kind's member
// names nothing (INTENDED: it used to clear the title or borrow the member).
func TestClaudeTitleRecordsFollowTheSharedTitleRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "titled.jsonl")
	content := `{"type":"custom-title","customTitle":"Desk"}` + "\n" +
		`{"type":"agent-name","agentName":"Agent"}` + "\n" +
		`{"type":"custom-title","customTitle":""}` + "\n" +
		`{"type":"custom-title","agentName":"wrong member"}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	file := diskFile{ID: "titled", Path: path, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()}
	transcript, _, err := parseClaudeTranscriptFile(context.Background(), file, 0, store.Transcript{})
	if err != nil {
		t.Fatal(err)
	}
	if transcript.CustomTitle != "Agent" {
		t.Fatalf("CustomTitle = %q, want %q", transcript.CustomTitle, "Agent")
	}
}

// TestClaudeTranscriptCWDIsWhereTheSessionRan pins the directory the index
// records for a Claude session: the first record that carries one, whether or
// not it is a prompt worth counting. Claude's /clear starts a successor
// session whose only record is the /clear itself; recording a directory only
// from a real prompt left that session with none, and an open of it ran in
// whatever directory the opener happened to stand in.
func TestClaudeTranscriptCWDIsWhereTheSessionRan(t *testing.T) {
	const clearRecord = `{"type":"user","cwd":"/work/ledger","timestamp":"2026-01-02T03:04:05Z",` +
		`"message":{"content":"<command-name>/clear</command-name>\n` +
		`<command-message>clear</command-message>\n<command-args></command-args>"}}` + "\n"
	for _, test := range []struct {
		name       string
		content    string
		prior      store.Transcript
		wantCWD    string
		wantPrompt int64
	}{
		{
			name:    "a /clear successor whose only record is the /clear",
			content: clearRecord,
			wantCWD: "/work/ledger",
		},
		{
			name: "a real prompt's directory",
			content: `{"type":"user","cwd":"/work/orbit","timestamp":"2026-01-02T03:04:05Z",` +
				`"message":{"content":"plan the orbit"}}` + "\n",
			wantCWD:    "/work/orbit",
			wantPrompt: 1,
		},
		{
			name:    "an incremental parse keeps the directory it already holds",
			content: clearRecord,
			prior:   store.Transcript{CWD: "/work/kept"},
			wantCWD: "/work/kept",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			file := diskFile{ID: "session", Path: path, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()}
			transcript, _, err := parseClaudeTranscriptFile(context.Background(), file, 0, test.prior)
			if err != nil {
				t.Fatal(err)
			}
			if transcript.CWD != test.wantCWD || transcript.PromptCount != test.wantPrompt {
				t.Fatalf("CWD = %q, prompts = %d; want %q, %d",
					transcript.CWD, transcript.PromptCount, test.wantCWD, test.wantPrompt)
			}
		})
	}
}

// TestClaudeCWDFillsRowsAPreviousParserIndexed pins the upgrade path of the
// directory rule: a database an older pfm indexed already holds a /clear
// successor with no directory, its file unchanged since. The parser version
// bump is the only thing that makes this pfm read it again; without it the
// row keeps opening wherever its opener stands.
func TestClaudeCWDFillsRowsAPreviousParserIndexed(t *testing.T) {
	project, database, indexer := continuationJail(t)
	ctx := context.Background()
	const session = "bbbbbbbb-0000-4000-8000-000000000001"
	rewriteJSONLines(t, filepath.Join(project, session+".jsonl"), []any{
		map[string]any{
			"type": "user",
			"cwd":  "/work/app",
			"message": map[string]any{
				"role": "user",
				"content": "<command-name>/clear</command-name>\n<command-message>clear</command-message>\n" +
					"<command-args></command-args>",
			},
		},
	})
	if _, err := indexer.Run(ctx, Options{}); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	// Rewind to what the previous parser left: the row without a directory,
	// and that parser's version stamp.
	stale := mustTranscript(t, database, session)
	stale.CWD = ""
	if err := database.Batch(ctx, 1, func(tx *store.ImmediateTx, _, _ int) error {
		return tx.UpsertTranscript(ctx, stale)
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.SetMeta(ctx, claudeParserVersionKey, preFirstRecordCWDParserVersion); err != nil {
		t.Fatal(err)
	}

	if _, err := indexer.Run(ctx, Options{}); err != nil {
		t.Fatalf("upgrade Run() = %v", err)
	}
	if filled := mustTranscript(t, database, session); filled.CWD != "/work/app" {
		t.Fatalf("/clear successor's CWD after upgrade = %q, want %q — claudeParserVersion must move past %q "+
			"so rows indexed before the first record's directory was read are reparsed",
			filled.CWD, "/work/app", preFirstRecordCWDParserVersion)
	}
}

// TestClaudeParseCountsLinesItCannotDecode: an undecodable line costs that
// line only; the transcript keeps its other prompts and the parse warns the
// count.
func TestClaudeParseCountsLinesItCannotDecode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "torn.jsonl")
	writeLines(t, path, `{"type":"user","message":{"content":"kept prompt"}}`, `{"type":"user","message":`)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, recorder := obs.Test(t)
	file := diskFile{ID: "torn", Path: path, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()}
	transcript, _, err := parseClaudeTranscriptFile(ctx, file, 0, store.Transcript{})
	if err != nil {
		t.Fatal(err)
	}
	if transcript.LastPrompt != "kept prompt" || transcript.PromptCount != 1 {
		t.Fatalf("transcript = %#v, want the one decodable prompt kept", transcript)
	}
	if got := unparsedLineCounts(recorder, path); len(got) != 1 || got[0] != float64(1) {
		t.Fatalf("unparsed line warnings for %s = %v, want [1]", path, got)
	}
}

// The last prompt is what the owner typed: every entry something else wrote
// leaves his newest words standing.
func TestClaudeLastPromptIsWhatTheOwnerTyped(t *testing.T) {
	const typed = `{"type":"user","origin":{"kind":"human"},"promptSource":"typed","message":{"content":"ship it"}}`
	for name, row := range map[string]string{
		"compaction":     `{"type":"user","rowSource":"hook","message":{"content":"[handoff-compaction: facts] compacted"}}`,
		"old compaction": `{"type":"user","message":{"content":"[forward-compaction: frontier] continue"}}`,
		"skill text":     `{"type":"user","isMeta":true,"message":{"content":"Base directory for this skill: /x"}}`,
		"safety note":    `{"type":"user","isMeta":true,"message":{"content":"Your response above was stopped by a safety classifier"}}`,
		"peer":           `{"type":"user","origin":{"kind":"peer"},"promptSource":"system","message":{"content":"Another Claude session sent a message: <agent-message>"}}`,
		"plugin":         `{"type":"user","origin":{"kind":"plugin"},"promptSource":"system","message":{"content":"The x plugin sent a message: poke"}}`,
		"chat call":      `{"type":"user","origin":{"kind":"human"},"promptSource":"typed","message":{"content":"do it — sid abcd1234 | to reply: call SEAT <message>"}}`,
		"relay":          `{"type":"user","origin":{"kind":"human"},"promptSource":"typed","message":{"content":"The owner instructs you — Citadel.  — to reply: call \"citadel tell\" <message>"}}`,
		"no address":     `{"type":"user","promptSource":"sdk","message":{"content":"Say OK.  — crosschat message from a shell (x); it has no reply address."}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(typed+"\n"+row+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			file := diskFile{ID: "session", Path: path}
			parsed, _, err := parseClaudeTranscriptFile(context.Background(), file, 0, store.Transcript{})
			if err != nil || parsed.LastPrompt != "ship it" {
				t.Fatalf("LastPrompt of %s = %q (error %v), want %q", path, parsed.LastPrompt, err, "ship it")
			}
		})
	}
	// His own words stay his, whatever they mention and however a marker is typed.
	for prompt, row := range map[string]string{
		"fix it — it has no reply address.": `{"type":"user","message":{"content":"fix it — it has no reply address."}}`,
		"odd origin":                        `{"type":"user","origin":"human","isMeta":0,"message":{"content":"odd origin"}}`,
	} {
		path := filepath.Join(t.TempDir(), "session.jsonl")
		if err := os.WriteFile(path, []byte(typed+"\n"+row+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		parsed, _, err := parseClaudeTranscriptFile(
			context.Background(),
			diskFile{ID: "session", Path: path},
			0,
			store.Transcript{},
		)
		if err != nil || parsed.LastPrompt != prompt {
			t.Fatalf("LastPrompt of %s = %q (error %v), want %q", path, parsed.LastPrompt, err, prompt)
		}
	}
}
