package picker

import (
	"bytes"
	"testing"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const menuUsage = "usage: pfm ls [-a|--all] [--plain|--tsv] [id] | pfm ls --killed [--tsv] | pfm ls --menu\n"

// `pfm ls --menu` is one answer of its own: beside another listing, a view
// or an id it is a usage error, before anything is read.
func TestMenuRefusesEveryOtherListing(t *testing.T) {
	testjail.Fleet(t)
	for _, args := range [][]string{
		{"--menu", "--plain"},
		{"--menu", "--tsv"},
		{"--killed", "--menu"},
		{"--menu", "--all"},
		{"--menu", "11111111-2222-4333-8444-555555555555"},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(args, &stdout, &stderr, pfmconfig.Runtime{}, nil)
		if code != 2 || stdout.String() != "" || stderr.String() != menuUsage {
			t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 2, nothing, %q",
				args, code, stdout.String(), stderr.String(), menuUsage)
		}
	}
}

// The menu's hidden part is the window's kills, newest first, each its
// chat's row and hiding time: a kill on the window's first second is in, one
// a second older and one with no time (the carrier file's) are out, and a
// kill naming no indexed chat has no row to show.
func TestMenuHiddenListsTheWindowNewestFirst(t *testing.T) {
	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	const now = int64(1_800_000_000)
	window := int64(7 * 24 * time.Hour / time.Second)
	transcript := func(id, title string) store.Transcript {
		return store.Transcript{
			UUID:        id,
			Path:        "/work/" + id + ".jsonl",
			CWD:         "/work/lab",
			PromptCount: 3,
			CustomTitle: title,
		}
	}
	data := fleet.Data{
		Transcripts: []store.Transcript{
			transcript("aaaaaaaa-0000-4000-8000-000000000001", "Newest"),
			transcript("aaaaaaaa-0000-4000-8000-000000000002", "First second"),
			transcript("aaaaaaaa-0000-4000-8000-000000000003", "Second too old"),
			transcript("aaaaaaaa-0000-4000-8000-000000000004", "Carrier only"),
			transcript("aaaaaaaa-0000-4000-8000-000000000005", "Never hidden"),
		},
		Killed: []store.Killed{
			{ID: "aaaaaaaa-0000-4000-8000-000000000002", KilledAt: now - window},
			{ID: "aaaaaaaa-0000-4000-8000-000000000003", KilledAt: now - window - 1},
			{ID: "aaaaaaaa-0000-4000-8000-000000000004"},
			{ID: "aaaaaaaa-0000-4000-8000-000000000001", KilledAt: now - 60},
			{ID: "bbbbbbbb-0000-4000-8000-000000000009", KilledAt: now - 30},
		},
	}
	hidden := menuHidden(fleet.Env{Paths: values, NowNS: now * int64(time.Second)}, data)
	type shown struct {
		ID, Name   string
		HiddenAtMS int64
	}
	want := []shown{
		{"aaaaaaaa-0000-4000-8000-000000000001", "Newest", (now - 60) * 1000},
		{"aaaaaaaa-0000-4000-8000-000000000002", "First second", (now - window) * 1000},
	}
	got := make([]shown, 0, len(hidden))
	for _, chat := range hidden {
		got = append(got, shown{chat.Row.ID, chat.Row.Name, chat.HiddenAtMS})
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("menuHidden() = %+v, want %+v", got, want)
	}
}
