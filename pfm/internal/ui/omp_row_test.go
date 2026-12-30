package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/theme"
)

func TestOMPRowsWearTheirOwnColourAndBadge(t *testing.T) {
	configureStyles(theme.Load("default"))
	for _, kind := range []compose.Kind{compose.LiveOMP, compose.ResumeOMP} {
		row := compose.Row{Kind: kind, Name: "an omp chat", Size: 2048}
		if got := (Model{}).rowBadges(row); got != "π" {
			t.Errorf("rowBadges(%s) = %q, want π", kind, got)
		}
		if got, want := engineHexOf(row), theme.Load("default").EngineRow[pfmengine.OMP]; got != want {
			t.Errorf("%s colour = %s, want omp's %s", kind, got, want)
		}
		if got := sizeBadge(row); got != formatSize(2048) {
			t.Errorf("%s size = %q, want its session file's", kind, got)
		}
	}
	counts := liveEngineCounts(
		[]compose.Row{{Kind: compose.LiveOMP}, {Kind: compose.ResumeOMP}, {Kind: compose.LiveClaude}},
	)
	if counts[pfmengine.OMP] != 1 || counts[pfmengine.Claude] != 1 {
		t.Errorf("live counts = %v, want one omp and one Claude", counts)
	}
}

// The launch wizard offers omp beside Claude and starts it on omp's account, asking its cache.
func TestTheWizardStartsAnOMPChat(t *testing.T) {
	snapshot := wizardSnapshot([]int{1}, nil, nil)
	snapshot.OMPPrimaryAccount, snapshot.OMPAccountIDs = 4, []int{4}
	snapshot.Rows = append(
		snapshot.Rows,
		compose.Row{Kind: compose.NewOMP, Name: compose.NewOMPName, Project: "p", CWD: "/p"},
	)
	model := walk(t, NewModel(snapshot), "enter")
	for range pfmengine.All() {
		if model.wizard.engine == pfmengine.OMP {
			break
		}
		model = walk(t, model, "right")
	}
	model = walk(t, model, "enter", "enter")
	outcome := model.Result()
	if outcome.Kind != OutcomeSelected || outcome.Row.Kind != compose.NewOMP || outcome.Row.Account != 4 ||
		outcome.PrimaryAccount != 4 || outcome.ClaudePrimaryAccount != 1 || !outcome.Cache1H {
		t.Fatalf("outcome = %+v, want a new omp chat on account 4 and Claude's primary kept", outcome)
	}
}

// With a second omp account the wizard asks which one, and a chat's row and its resume show the one it runs on.
func TestTheWizardAsksForTheOMPAccount(t *testing.T) {
	snapshot := wizardSnapshot(nil, nil, nil)
	snapshot.OMPPrimaryAccount, snapshot.OMPAccountIDs = 1, []int{1, 2}
	snapshot.Rows = []compose.Row{{Kind: compose.NewOMP, Name: compose.NewOMPName, Project: "p", CWD: "/p"}}
	model := walk(t, NewModel(snapshot), "enter")
	if model.wizard.step != wizardAccount {
		t.Fatalf("step = %s, want the account", wizardStepNames[model.wizard.step])
	}
	if outcome := walk(t, model, "right", "enter", "enter").Result(); outcome.Kind != OutcomeSelected ||
		outcome.PrimaryAccount != 2 || outcome.Row.Account != 2 {
		t.Fatalf("outcome = %+v, want a new omp chat on account 2", outcome)
	}

	stored := compose.Row{Kind: compose.ResumeOMP, ID: "s", Name: "port", Project: "p", CWD: "/p", Account: 2}
	if got, want := (Model{}).rowBadges(stored), "π "+accountEmoji(pfmengine.OMP, 2); got != want {
		t.Errorf("badges = %q, want %q", got, want)
	}
	snapshot.Rows = []compose.Row{stored}
	outcome := walk(t, NewModel(snapshot), "enter", "enter", "enter").Result()
	if outcome.Resume == nil || outcome.Resume.Account != 2 {
		t.Fatalf("resume = %+v, want the chat's own account 2", outcome.Resume)
	}
}

// The legend names omp only in a sky that shows one of its chats.
func TestTheSkyLegendNamesOMPWhereItIsDrawn(t *testing.T) {
	configureStyles(theme.Load("default"))
	for engine, want := range map[pfmengine.ID]string{
		pfmengine.Claude: "✳ claude  ▲ codex  ◆ opencode  ✹ project",
		pfmengine.OMP:    "✳ claude  ▲ codex  ◆ opencode  π omp  ✹ project",
	} {
		canvas := NewCanvas(100, 4)
		drawCosmosLegend(canvas, compose.CosmosGraph{Nodes: []compose.CosmosNode{{Engine: string(engine)}}}, false)
		first, _, _ := strings.Cut(ansi.Strip(canvas.render()), "\n")
		if got := strings.TrimSpace(first); got != want {
			t.Errorf("a sky of %s reads %q, want %q", engine, got, want)
		}
	}
}
