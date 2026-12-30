package ui

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// ompSnapshot is a picker on row with Claude's account 1 and omp's accounts 1 and 2, Claude's cache being 1h.
func ompSnapshot(row compose.Row, memory fleetdb.LaunchMemory) Snapshot {
	snapshot := wizardSnapshot([]int{1}, nil, nil)
	snapshot.OMPPrimaryAccount, snapshot.OMPAccountIDs = 1, []int{1, 2}
	snapshot.MergeNewChat = true
	snapshot.Rows = []compose.Row{row}
	snapshot.LastLaunch = memory
	return snapshot
}

// The cache step of an omp chat opens on the account's last choice, else 1h, and leaves Claude's alone: account
// 1 of each is another account.
func TestTheWizardAsksAnOMPChatsCache(t *testing.T) {
	newChat := compose.Row{Kind: compose.NewOMP, Name: compose.NewOMPName, Project: "p", CWD: "/p"}
	stored := compose.Row{Kind: compose.ResumeOMP, ID: "s1", Name: "port", Project: "p", CWD: "/p"}
	stored5M, stored1H := stored, stored
	stored5M.C5M, stored1H.C1H = true, true
	short := fleetdb.LaunchMemory{OMPCache1H: map[int]bool{1: false}}
	for _, test := range []struct {
		name    string
		row     compose.Row
		memory  fleetdb.LaunchMemory
		keys    []string
		account int
		want    bool
	}{
		{"new, never chosen", newChat, fleetdb.LaunchMemory{}, []string{"enter", "enter", "enter"}, 1, true},
		{"new, the other chip", newChat, fleetdb.LaunchMemory{}, []string{"enter", "enter", "right", "enter"}, 1, false},
		{"new, 5m last time", newChat, short, []string{"enter", "enter", "enter"}, 1, false},
		{"new, 5m last time on the other account", newChat, short, []string{"enter", "right", "enter", "enter"}, 2, true},
		{
			"new, Claude's 5m is not omp's", newChat,
			fleetdb.LaunchMemory{Cache1H: map[int]bool{1: false}},
			[]string{"enter", "enter", "enter"},
			1, true,
		},
		{"resume, never chosen", stored, fleetdb.LaunchMemory{}, []string{"enter", "enter", "enter"}, 1, true},
		{"resume, never chosen, 5m on its account", stored, short, []string{"enter", "enter", "enter"}, 1, false},
		{"resume of a 5m chat", stored5M, fleetdb.LaunchMemory{}, []string{"enter", "enter", "enter"}, 1, false},
		{"resume of a 1h chat", stored1H, short, []string{"enter", "enter", "enter"}, 1, true},
		{"resume, the other chip", stored1H, short, []string{"enter", "enter", "right", "enter"}, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			opened := NewModel(ompSnapshot(test.row, test.memory))
			claude := opened.defaultCache(pfmengine.Claude, 1)
			model := walk(t, opened, test.keys...)
			result := model.Result()
			account, cache := result.PrimaryAccount, result.Cache1H
			if test.row.Kind.IsResumable() {
				if result.Resume == nil {
					t.Fatalf("result %+v, want a resume choice", result)
				}
				account, cache = result.Resume.Account, result.Resume.Cache1H
			}
			if result.Kind != OutcomeSelected || account != test.account || cache != test.want {
				t.Errorf("result %+v on account %d, 1h %t; want account %d, 1h %t",
					result, account, cache, test.account, test.want)
			}
			if got := model.defaultCache(pfmengine.Claude, 1); got != claude || model.cache1H != opened.cache1H {
				t.Errorf("an omp choice moved Claude's cache to %t (picker %t)", got, model.cache1H)
			}
			for account, chosen := range test.memory.OMPCache1H {
				if opened.remembered.OMPCache1H[account] != chosen {
					t.Errorf("the walk wrote into the memory it opened on: %v", opened.remembered.OMPCache1H)
				}
			}
		})
	}
}

func TestAClaudeChoiceLeavesOMPsCache(t *testing.T) {
	row := compose.Row{Kind: compose.NewClaude, Name: "New Claude chat", Project: "p", CWD: "/p"}
	model := walk(t, NewModel(ompSnapshot(row, fleetdb.LaunchMemory{})), "enter", "right", "enter")
	if result := model.Result(); result.Kind != OutcomeSelected || result.Cache1H {
		t.Fatalf("result %+v, want a Claude chat on 5m", result)
	}
	if !model.defaultCache(pfmengine.OMP, 1) {
		t.Error("Claude's 5m became omp's")
	}
}

func TestTheOMPCacheStepIsDrawn(t *testing.T) {
	row := compose.Row{Kind: compose.ResumeOMP, ID: "s1", Name: "port", Project: "p", CWD: "/p", C5M: true}
	snapshot := ompSnapshot(row, fleetdb.LaunchMemory{})
	snapshot.OMPAccountIDs = []int{1}
	model := walk(t, NewModel(snapshot), "enter")
	shown := ""
	for _, part := range model.wizardSpans(row, 60, "", "") {
		shown += part.text
	}
	want := "Resume " + pfmengine.MustLookup(pfmengine.OMP).Short + " › ◖ 5m ◗ [ 1h ]"
	if shown != want {
		t.Errorf("cache step row = %q, want %q", shown, want)
	}
}

// The reboot key starts an omp chat again on its own last choice, never on the picker's Claude cache.
func TestRebootKeepsAnOMPChatsCache(t *testing.T) {
	for _, test := range []struct {
		long, short, want bool
	}{{true, false, true}, {false, true, false}, {false, false, true}} {
		row := compose.Row{
			Kind: compose.LiveOMP, ID: "s1", Name: "port", Project: "p", CWD: "/p", Socket: "om-1-1-1", PaneID: "%0",
			C1H: test.long, C5M: test.short,
		}
		snapshot := ompSnapshot(row, fleetdb.LaunchMemory{Cache1H: map[int]bool{1: false}})
		model, _ := applyKey(t, NewModel(snapshot), controlKey('o'))
		if result := model.Result(); result.Kind != OutcomeReboot || result.Cache1H != test.want {
			t.Errorf("reboot of %+v = %+v, want 1h %t", row, result, test.want)
		}
	}
}

func TestTheHeaderShowsOMPsCacheWhereOnlyOMPHasAccounts(t *testing.T) {
	snapshot := ompSnapshot(compose.Row{Kind: compose.NewOMP}, fleetdb.LaunchMemory{OMPCache1H: map[int]bool{1: false}})
	if model := NewModel(snapshot); !model.headerCache() {
		t.Error("beside a Claude account the header shows omp's 5m")
	}
	snapshot.AccountIDs = nil
	if model := NewModel(snapshot); model.headerCache() {
		t.Error("with omp alone the header shows 1h, want omp's 5m")
	}
}
