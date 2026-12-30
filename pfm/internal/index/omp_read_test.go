package index

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestOMPReadsOnFromTheLastWholeLine(t *testing.T) {
	jail := newOMPJail(t)
	path := jail.path(ompChatA)
	writeLines(t, path, ompSlot("Pears", "auto"), ompHeader(ompChatA, ""), ompAsked(4, "one"), ompAnswered(5, 0.1))
	whole := ompAsked(6, "two") + "\n"
	appendText(t, path, whole[:20]) // omp is still writing this line
	_, rows := jail.run()
	if row := rows[ompChatA]; row.PromptCount != 1 || row.Fault != "" || row.ParsedOffset != row.Size-20 {
		t.Fatalf("with a half-written line: %+v, want one prompt, no fault, and the line left unread", row)
	}
	appendText(t, path, whole[20:]+ompAnswered(7, 0.2)+"\n")
	counters, rows := jail.run()
	if row := rows[ompChatA]; row.PromptCount != 2 || row.AssistantCount != 2 || row.CostNanoUSD != 300_000_000 ||
		row.FirstPrompt != "one" || counters.DeltaParsed != 1 || counters.FullParsed != 0 {
		t.Fatalf("after the append: %+v, counters %+v; want the new turn alone added", row, counters)
	}

	// omp's own rewrite of the file replaces it: a longer one is read whole, never continued.
	writeLines(
		t,
		path+".new",
		ompSlot("Pears", "auto"),
		ompHeader(ompChatA, ""),
		ompAsked(
			4,
			"one, reworded to be a good deal longer than every line the file held before it, twice over: "+strings.Repeat(
				"x",
				4000,
			),
		),
		ompAnswered(5, 0.4),
	)
	must(t, os.Rename(path+".new", path))
	counters, rows = jail.run()
	if row := rows[ompChatA]; row.PromptCount != 1 || row.CostNanoUSD != 400_000_000 || counters.FullParsed != 1 {
		t.Fatalf("after a rewrite: %+v, counters %+v; want the new file's own counts", row, counters)
	}
}

// A file rewritten in place under its old inode, as a filesystem that reuses inodes leaves one, is read whole: the
// bytes before the offset are no longer the ones that were read.
func TestOMPReadsARewriteUnderTheSameInodeWhole(t *testing.T) {
	jail := newOMPJail(t)
	path := jail.path(ompChatA)
	writeLines(t, path, ompSlot("Pears", "auto"), ompHeader(ompChatA, ""), ompAsked(4, "one"), ompAnswered(5, 0.1))
	_, before := jail.run()
	writeLines(t, path, ompSlot("Pears", "auto"), ompHeader(ompChatA, ""),
		ompAsked(4, strings.Repeat("reworded ", 400)), ompAsked(5, "two"), ompAsked(6, "three"), ompAnswered(7, 0.4))
	counters, rows := jail.run()
	row := rows[ompChatA]
	if row.Inode != before[ompChatA].Inode || row.Size <= before[ompChatA].ParsedOffset {
		t.Fatalf("the rewrite is not under the old inode past the old offset: %+v", row)
	}
	if row.PromptCount != 3 || row.CostNanoUSD != 400_000_000 || counters.FullParsed != 1 || counters.DeltaParsed != 0 {
		t.Fatalf("after the rewrite: %+v, counters %+v; want the new file's own counts", row, counters)
	}
}

// A damaged file is a row that says so, beside the others, and the reason
// leaves with the damage. A file whose header is still being written is no fault.
func TestOMPDamagedFileIsANamedFault(t *testing.T) {
	jail := newOMPJail(t)
	good, path := jail.path(ompChatA), jail.path(ompChatB)
	writeLines(t, good, ompSlot("Kept", "auto"), ompHeader(ompChatA, ""), ompAsked(4, "hi"))
	writeLines(t, path, ompSlot("Broken", "auto"), ompHeader(ompChatB, ""), ompAsked(4, "hi"), ompAnswered(5, 0.5))
	jail.run()

	content, err := os.ReadFile(path)
	must(t, err)
	must(
		t,
		os.WriteFile(path, bytes.Replace(content, []byte(`{"type":"session"`), []byte("#### damaged ####"), 1), 0o600),
	)
	_, rows := jail.run()
	fault := "no omp session header in " + path
	if row := rows[ompChatB]; row.Fault != fault || row.Title != "Broken" || row.PromptCount != 1 {
		t.Fatalf("damaged chat = %+v, want its last good read and the fault %q", row, fault)
	}
	if rows[ompChatA].Fault != "" || rows[ompChatA].Title != "Kept" {
		t.Fatalf("its neighbour = %+v, want it untouched", rows[ompChatA])
	}
	counters, _ := jail.run()
	assertNoChangeCounters(t, counters, 2)

	must(t, os.WriteFile(path, append(content, ompAsked(6, "again")+"\n"...), 0o600))
	if _, rows = jail.run(); rows[ompChatB].Fault != "" || rows[ompChatB].PromptCount != 2 {
		t.Fatalf("repaired chat = %+v, want no fault and both prompts", rows[ompChatB])
	}

	must(t, os.WriteFile(path, []byte(ompSlot("Born", "auto")+"\n"+ompHeader(ompChatB, "")[:30]), 0o600))
	if _, rows = jail.run(); rows[ompChatB].Fault != "" || rows[ompChatB].PromptCount != 0 {
		t.Fatalf("half-written chat = %+v, want its name and no fault", rows[ompChatB])
	}
	must(t, os.Remove(path))
	counters, rows = jail.run()
	if len(rows) != 1 || counters.Deleted != 1 {
		t.Fatalf("after a removal: rows %v, counters %+v", rows, counters)
	}
}
