package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/store"
)

const (
	ompChatA = "0192e4a0-0000-7000-8000-00000000000a"
	ompChatB = "0192e4a0-0000-7000-8000-00000000000b"
)

// ompJail is an omp agent directory of invented chats and an index over it.
type ompJail struct {
	t        *testing.T
	root     string
	database *store.Store
	indexer  *Indexer
}

func newOMPJail(t *testing.T) ompJail {
	t.Helper()
	root := filepath.Join(t.TempDir(), "agent")
	database := openIndexStore(t)
	t.Cleanup(func() { closeAndReport(t, database) })
	indexer, err := newWithRoots(database, map[pfmengine.ID][]string{pfmengine.OMP: {root}})
	must(t, err)
	return ompJail{t: t, root: root, database: database, indexer: indexer}
}

func (jail ompJail) path(id string) string {
	return filepath.Join(jail.root, "sessions", "-orchard", "2026-05-04T03-02-01-000Z_"+id+".jsonl")
}

// run indexes and returns the pass's counters and every row by id.
func (jail ompJail) run() (Counters, map[string]store.OMPSession) {
	jail.t.Helper()
	counters, err := jail.indexer.Run(context.Background(), Options{})
	must(jail.t, err)
	sessions, err := jail.database.OMPSessions(context.Background())
	must(jail.t, err)
	byID := make(map[string]store.OMPSession, len(sessions))
	for index := range sessions {
		byID[sessions[index].ID] = sessions[index]
	}
	return counters, byID
}

// ompSlot is the 256-byte title slot, its newline included, as omp pads it.
func ompSlot(title, source string) string {
	head := fmt.Sprintf(
		`{"type":"title","v":1,"title":%q,"source":%q,"updatedAt":"2026-05-04T03:02:01.000Z","pad":"`,
		title,
		source,
	)
	return head + strings.Repeat(" ", 256-1-len(head)-2) + `"}`
}

func ompHeader(id, extra string) string {
	return `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-05-04T03:02:01.000Z","cwd":"/work/orchard"` + extra + `}`
}

func ompEntry(minute int, body string) string {
	return fmt.Sprintf(
		`{"type":"message","id":"e%d","parentId":null,"timestamp":"2026-05-04T03:%02d:00.000Z","message":%s}`,
		minute,
		minute,
		body,
	)
}

func ompAsked(minute int, text string) string {
	return ompEntry(
		minute,
		fmt.Sprintf(`{"role":"user","attribution":"user","content":[{"type":"text","text":%q}]}`, text),
	)
}

func ompAnswered(minute int, cost float64) string {
	return ompEntry(
		minute,
		fmt.Sprintf(`{"role":"assistant","provider":"acme","model":"pear-1","content":[{"type":"text","text":"done"}],`+
			`"usage":{"input":10,"output":3,"cacheRead":100,"cacheWrite":7,"totalTokens":120,"cost":{"total":%g}}}`, cost),
	)
}

func appendText(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = file.WriteString(text)
	must(t, err)
	must(t, file.Close())
}

func TestOMPIndexesEachChatWithItsCountsAndCost(t *testing.T) {
	jail := newOMPJail(t)
	writeLines(
		t,
		jail.path(ompChatA),
		ompSlot("Prune the pears", "user"),
		ompHeader(ompChatA, `,"parentSession":"`+ompChatB+`","forkTrigger":"fork"`),
		`{"type":"model_change","id":"m","parentId":null,"timestamp":"2026-05-04T03:03:00.000Z","model":"acme/plum-2"}`,
		ompAsked(4, "Which pears are ripe?"),
		ompEntry(5, `{"role":"user","attribution":"agent","content":"a reminder omp wrote"}`),
		ompAnswered(6, 0.25),
		ompEntry(
			7,
			`{"role":"toolResult","toolCallId":"c","toolName":"read","content":[{"type":"text","text":"\"user\""}]}`,
		),
		`{"type":"model_usage","id":"u","parentId":"e6","timestamp":"2026-05-04T03:08:00.000Z","purpose":"title","provider":"acme","model":"pip-0","usage":{"input":5,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":6,"cost":{"total":0.0000346}}}`,
		`{"type":"model_change","id":"n","parentId":"e6","timestamp":"2026-05-04T03:09:00.000Z","model":"acme/side-9","role":"smol"}`,
	)
	// A chat opened with a skill command, in a file older than the title slot.
	writeLines(
		t,
		jail.path(ompChatB),
		ompHeader(ompChatB, `,"title":"Older","titleSource":"auto"`),
		`{"type":"custom_message","id":"s","parentId":null,"timestamp":"2026-05-04T03:04:00.000Z","customType":"skill-prompt","attribution":"user","display":true,"content":"the skill's long text","details":{"name":"graft","args":"the plum"}}`,
	)
	// A sub-agent's file lies in its chat's directory and is no chat.
	writeLines(
		t,
		filepath.Join(strings.TrimSuffix(jail.path(ompChatA), ".jsonl"), "Picker.jsonl"),
		ompHeader("nested", ""),
	)

	counters, rows := jail.run()
	if len(rows) != 2 || counters.FilesSeen != 2 || counters.FullParsed != 2 {
		t.Fatalf("indexed %d chats, counters %+v; want the two chats and no sub-agent", len(rows), counters)
	}
	info, err := os.Stat(jail.path(ompChatA))
	must(t, err)
	at := func(minute, second int) int64 {
		return time.Date(2026, 5, 4, 3, minute, second, 0, time.UTC).UnixMilli()
	}
	got := rows[ompChatA]
	if got.Inode == 0 || got.Anchor == "" {
		t.Errorf("the row records inode %d and anchor %q; want both", got.Inode, got.Anchor)
	}
	got.Device, got.Inode, got.Anchor = 0, 0, ""
	want := store.OMPSession{
		ID:               ompChatA,
		Path:             jail.path(ompChatA),
		Size:             info.Size(),
		MTimeNS:          info.ModTime().UnixNano(),
		ParsedOffset:     info.Size(),
		Title:            "Prune the pears",
		UserTitle:        true,
		Directory:        "/work/orchard",
		ParentID:         ompChatB,
		Model:            "acme/pear-1",
		FirstPrompt:      "Which pears are ripe?",
		PromptCount:      1,
		AssistantCount:   1,
		TokensInput:      15,
		TokensOutput:     4,
		TokensCacheRead:  100,
		TokensCacheWrite: 7,
		CostNanoUSD:      250_034_600,
		TimeCreatedMS:    at(2, 1),
		TimeUpdatedMS:    at(6, 0),
	}
	if got != want {
		t.Errorf("chat A = %+v\nwant     %+v", got, want)
	}
	if b := rows[ompChatB]; b.Title != "Older" || b.UserTitle || b.PromptCount != 1 ||
		b.FirstPrompt != "/skill:graft the plum" {
		t.Errorf("chat B = %+v, want its header title and the skill command as its prompt", b)
	}

	counters, _ = jail.run()
	assertNoChangeCounters(t, counters, 2)
}

// A chat with no prompt is left out of the resume list; one that took over another's work is no such chat.
func TestOMPHandoffOpeningCountsAsAPrompt(t *testing.T) {
	jail := newOMPJail(t)
	writeLines(
		t,
		jail.path(ompChatA),
		ompHeader(ompChatA, `,"title":"Prune the pears","titleSource":"auto"`),
		`{"type":"custom_message","id":"o","parentId":null,"timestamp":"2026-05-04T03:04:00.000Z","customType":"professor-handoff-opening","attribution":"agent","display":true,"content":"[handoff] You take over"}`,
		ompAnswered(6, 0.25),
	)
	if _, rows := jail.run(); rows[ompChatA].PromptCount != 1 || rows[ompChatA].FirstPrompt != "" {
		t.Errorf("chat = %+v, want one prompt and none of its text as the first", rows[ompChatA])
	}
}

// omp rewrites the title in place: the file keeps its size, and only its head is read again.
func TestOMPTitleChangeIsNoticedWithoutASizeChange(t *testing.T) {
	jail := newOMPJail(t)
	path := jail.path(ompChatA)
	writeLines(t, path, ompSlot("", "auto"), ompHeader(ompChatA, ""), ompAsked(4, "hello"), ompAnswered(5, 0.5))
	_, before := jail.run()

	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	must(t, err)
	_, err = file.WriteAt([]byte(ompSlot("Renamed", "user")+"\n"), 0)
	must(t, err)
	must(t, file.Close())
	later := time.Now().Add(time.Second)
	must(t, os.Chtimes(path, later, later))

	counters, after := jail.run()
	want := before[ompChatA]
	want.Title, want.UserTitle, want.MTimeNS = "Renamed", true, after[ompChatA].MTimeNS
	if after[ompChatA] != want || want.Size != after[ompChatA].Size {
		t.Errorf("after the rename: %+v\nwant %+v", after[ompChatA], want)
	}
	if counters.DeltaParsed != 1 || counters.FullParsed != 0 || counters.BytesRead != 0 {
		t.Errorf("counters = %+v, want no entry read again", counters)
	}
}

// omp mv and a copy leave one id in two files: the newest is the chat, on every pass.
func TestOMPOneIDInTwoFilesIsOneChat(t *testing.T) {
	jail := newOMPJail(t)
	moved := filepath.Join(jail.root, "sessions", "-another", filepath.Base(jail.path(ompChatA)))
	writeLines(t, jail.path(ompChatA), ompSlot("New", "auto"), ompHeader(ompChatA, ""))
	writeLines(t, moved, ompSlot("Old", "auto"), ompHeader(ompChatA, ""))
	past := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(moved, past, past))
	for pass := range 3 {
		if _, rows := jail.run(); len(rows) != 1 || rows[ompChatA].Title != "New" {
			t.Fatalf("pass %d: %v, want the newest file's row", pass, rows)
		}
	}
	ctx := context.Background()
	if got, err := OMPSessionFile(ctx, jail.root, ompChatA); err != nil || got != jail.path(ompChatA) {
		t.Errorf("OMPSessionFile = %q, %v; want the newest file", got, err)
	}
	if got, err := OMPSessionFile(ctx, jail.root, ompChatB); err != nil || got != "" {
		t.Errorf("OMPSessionFile of no chat = %q, %v; want none and no error", got, err)
	}
}
