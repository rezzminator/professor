package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// sizeBadge is formatSize, but an OpenCode row (no file size, always 0) shows "—" rather than a lying "0B".
func sizeBadge(row compose.Row) string {
	if compose.EngineForKind(row.Kind) == pfmengine.OpenCode {
		return "—"
	}
	return formatSize(row.Size)
}

func (picker PlainPicker) Pick(
	_ context.Context,
	snapshot Snapshot,
) (Outcome, error) {
	if picker.Writer == nil {
		return Outcome{}, errors.New("plain picker requires a writer")
	}
	_, err := io.WriteString(picker.Writer, RenderPlain(snapshot))
	return passiveOutcome(snapshot), err
}

func (picker TSVPicker) Pick(
	_ context.Context,
	snapshot Snapshot,
) (Outcome, error) {
	if picker.Writer == nil {
		return Outcome{}, errors.New("TSV picker requires a writer")
	}
	_, err := io.WriteString(picker.Writer, RenderTSV(snapshot))
	return passiveOutcome(snapshot), err
}

func passiveOutcome(snapshot Snapshot) Outcome {
	return Outcome{
		Kind:                 OutcomeNone,
		PrimaryAccount:       validAccount(snapshot.PrimaryAccount, snapshot.AccountIDs),
		ClaudePrimaryAccount: validAccount(snapshot.PrimaryAccount, snapshot.AccountIDs),
		Cache1H:              snapshot.Cache1H,
		Query:                snapshot.InitialQuery,
	}
}

// RenderPlain is the non-ANSI human-readable twin of the fancy list.
func RenderPlain(snapshot Snapshot) string {
	model := NewModel(snapshot)
	var output strings.Builder
	previous := ""
	rows := model.VisibleRows()
	for index := range rows {
		row := &rows[index]
		project := cleanField(row.Project)
		if project == "" {
			project = "?"
		}
		if project != previous {
			if output.Len() != 0 {
				output.WriteByte('\n')
			}
			fmt.Fprintf(&output, "[%s]\n", project)
			previous = project
		}
		parts := []string{
			rowMarker(row.Kind) + " " +
				clipRunesEllipsis(cleanField(row.ShownName()), 30),
		}
		if badges := stripANSI(model.rowBadges(*row)); badges != "" {
			parts = append(parts, badges)
		}
		parts = append(
			parts,
			fmt.Sprintf("%dp", row.PromptCount),
			sizeBadge(*row),
			formatAge(*row, snapshot.NowNS),
		)
		fmt.Fprintln(&output, strings.Join(parts, "  "))
	}
	return output.String()
}

// RenderTSV is stable and lossless for identifiers while sanitizing embedded
// tabs/newlines in display fields.
func RenderTSV(snapshot Snapshot) string {
	model := NewModel(snapshot)
	var output strings.Builder
	output.WriteString(
		"kind\tid\tproject\tcwd\tname\tprompts\tsize\tactivity_ns\taccount\tkilled\tsocket\n",
	)
	rows := model.VisibleRows()
	for index := range rows {
		row := &rows[index]
		fields := []string{
			row.Kind.String(),
			row.ID,
			cleanField(row.Project),
			cleanField(row.CWD),
			cleanField(row.ShownName()),
			strconv.FormatInt(row.PromptCount, 10),
			strconv.FormatInt(row.Size, 10),
			strconv.FormatInt(row.ActivityNS, 10),
			strconv.Itoa(row.Account),
			strconv.FormatBool(row.Killed),
			row.Socket,
		}
		for index := range fields {
			fields[index] = tsvField(fields[index])
		}
		output.WriteString(strings.Join(fields, "\t"))
		output.WriteByte('\n')
	}
	return output.String()
}

// MenuContract numbers the shape of `pfm ls --menu`'s answer by the law of the
// agents door's AgentsContract: the professor plugin's menu reads no answer
// under another number. Raise it on every change a reader of the answer sees.
const MenuContract = 1

// MenuHiddenWindowDays is how far back `pfm ls --menu` lists hidden chats.
const MenuHiddenWindowDays = 7

// MenuHidden is one chat hidden within the window: its row as the killed view
// composes it, and when it was hidden in milliseconds since the epoch.
type MenuHidden struct {
	Row        compose.Row
	HiddenAtMS int64
}

type menuAnswer struct {
	Contract         int       `json:"contract"`
	At               int64     `json:"at"`
	HiddenWindowDays int       `json:"hiddenWindowDays"`
	Rows             []menuRow `json:"rows"`
}

type menuRow struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Engine   string `json:"engine"`
	Project  string `json:"project"`
	CWD      string `json:"cwd"`
	Name     string `json:"name"`
	Prompts  int64  `json:"prompts"`
	Activity int64  `json:"activity"`
	State    string `json:"state"`
	HiddenAt int64  `json:"hiddenAt"`
}

const menuWorking, menuIdle, menuBlocked = "working", "idle", "blocked" // a live row's states
// menuStates maps Herdr's agent status onto a live row's state ("done": a turn finished unseen), else unknown.
var menuStates = map[string]string{
	menuWorking: menuWorking, menuIdle: menuIdle, "done": menuIdle, menuBlocked: menuBlocked,
}

// RenderMenu is `pfm ls --menu`'s answer: the rows RenderTSV lists, in its
// order, then each hidden chat not among them, in the order given.
func RenderMenu(snapshot Snapshot, hidden []MenuHidden) ([]byte, error) {
	answer := menuAnswer{
		Contract: MenuContract, At: snapshot.NowNS / 1e6, HiddenWindowDays: MenuHiddenWindowDays, Rows: []menuRow{},
	}
	listed := make(map[string]bool)
	rows := NewModel(snapshot).VisibleRows()
	for index := range rows {
		row := &rows[index]
		kind, state := menuKind(*row)
		if kind == "" {
			continue // a workbench error row names no chat to show
		}
		listed[row.ID] = row.ID != ""
		answer.Rows = append(answer.Rows, newMenuRow(*row, kind, state, 0))
	}
	for index := range hidden {
		if chat := &hidden[index]; !listed[chat.Row.ID] {
			answer.Rows = append(answer.Rows, newMenuRow(chat.Row, "hidden", "", chat.HiddenAtMS))
		}
	}
	body, err := json.Marshal(answer)
	return append(body, '\n'), err
}

// menuKind is a listed row's menu kind and a live one's state; a chat at a startup prompt waits on its person.
func menuKind(row compose.Row) (kind, state string) {
	switch row.Kind {
	case compose.Booting:
		return "live", menuBlocked
	case compose.LiveClaude, compose.LiveCodex, compose.LiveOpenCode, compose.LiveSplit, compose.Agent:
		return "live", cmp.Or(menuStates[row.AgentStatus], "unknown")
	case compose.ResumeClaude, compose.ResumeCodex, compose.ResumeOpenCode:
		return "resume", ""
	case compose.NewClaude, compose.NewCodex, compose.NewOpenCode:
		return "new", ""
	}
	return "", ""
}

func newMenuRow(row compose.Row, kind, state string, hiddenAtMS int64) menuRow {
	if kind == "new" {
		row.ID = "" // a new-chat row is no chat yet
	}
	return menuRow{
		ID: row.ID, Kind: kind, Engine: pfmengine.MustLookup(compose.EngineForKind(row.Kind)).LongName,
		Project: cleanField(row.Project), CWD: cleanField(row.CWD), Name: cleanField(row.ShownName()),
		Prompts: row.PromptCount, Activity: row.ActivityNS / 1e6, State: state, HiddenAt: hiddenAtMS,
	}
}

func tsvField(value string) string {
	return strings.Map(func(runeValue rune) rune {
		switch runeValue {
		case '\t', '\n', '\r', 0:
			return ' '
		default:
			return runeValue
		}
	}, value)
}

func stripANSI(value string) string {
	return ansi.Strip(value)
}

var (
	_ Picker = PlainPicker{}
	_ Picker = TSVPicker{}
)
