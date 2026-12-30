package themesync

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ompThemeName is the theme pfm writes and both of omp's slots name. omp
// resolves its built-in names first; none is called professor.
const ompThemeName = "professor"

// ompGenerationVar carries the generation in the theme file. omp reads `vars`
// as colours and resolves only those a token names, so the number is spelled
// as one (#00002a is generation 42) and stays valid however omp checks them.
const ompGenerationVar = "pfmGeneration"

// ompThinkingTokens are the thinking levels, quietest first.
var ompThinkingTokens = []string{
	"thinkingOff", "thinkingMinimal", "thinkingLow", "thinkingMedium", "thinkingHigh", "thinkingXhigh", "thinkingMax",
}

// ompAgentTokens are the agent name colours, in the order agents arrive.
var ompAgentTokens = []string{"subagent1", "subagent2", "subagent3", "subagent4", "subagent5", "subagent6"}

// ompThemeDocument is omp's custom theme file. omp rejects one that lacks a
// required colour and draws its built-in dark theme instead.
type ompThemeDocument struct {
	Name     string            `json:"name"`
	Vars     map[string]string `json:"vars"`
	Colors   map[string]string `json:"colors"`
	Terminal ompTerminal       `json:"terminal"`
}

// ompTerminal is the palette omp's coloured Markdown paints from.
type ompTerminal struct {
	Background string     `json:"background"`
	Foreground string     `json:"foreground"`
	ANSI       [16]string `json:"ansi"`
}

// ompThemeRender is the theme file for one side of applied at one generation.
func ompThemeRender(applied Applied, appearance Appearance, generation int) ([]byte, error) {
	colors, terminal, err := ompColours(applied.Value, applied.variant(appearance), appearance)
	if err != nil {
		return nil, err
	}
	content, err := json.MarshalIndent(ompThemeDocument{
		Name:   ompThemeName,
		Vars:   map[string]string{ompGenerationVar: fmt.Sprintf("#%06x", generation)},
		Colors: colors, Terminal: terminal,
	}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("themesync: encode the omp theme: %w", err)
	}
	return append(content, '\n'), nil
}

// ompThemeGeneration is the generation a theme file carries, 0 for a file
// that is not pfm's render.
func ompThemeGeneration(content []byte) int {
	var document ompThemeDocument
	if err := json.Unmarshal(content, &document); err != nil {
		return 0 // the caller reports the file as differing from the render
	}
	generation, err := strconv.ParseInt(strings.TrimPrefix(document.Vars[ompGenerationVar], "#"), 16, 0)
	if err != nil {
		return 0
	}
	return int(generation)
}

// The hues by name, and the text role: each is a palette token, a theme key and
// the name an error gives it.
const (
	ompRed    = "red"
	ompGreen  = "green"
	ompYellow = "yellow"
	ompBlue   = "blue"
	ompPurple = "purple"
	ompCyan   = "cyan"
	ompText   = "text"
)

// ompColours maps a variant onto every colour token of an omp theme, through
// the roles and the syntax the VS Code theme derives from the same palette.
// Card backgrounds are quiet tints body text reads on at 7:1. Every text
// token is lifted to its floor on the background and on each card, since omp
// draws most of them on both: 4.5:1, or 3.5:1 for what sits back (dim text,
// comments). theme names the theme in an error.
func ompColours(theme string, variant Variant, side Appearance) (map[string]string, ompTerminal, error) {
	tokens := map[string]string{} // the hues under the names deriveVariant read them by
	for index, hue := range []string{ompRed, ompGreen, ompYellow, ompBlue, ompPurple, ompCyan} {
		tokens[hue+"_FOR_SUBAGENTS_ONLY"] = variant.ANSI[index+1]
	}
	roles, err := readVSCodeRoles(theme, tokens, variant, side)
	if err != nil {
		return nil, ompTerminal{}, err
	}
	syntax, err := readVSCodeSyntax(theme, tokens, roles)
	if err != nil {
		return nil, ompTerminal{}, err
	}
	red := ompHueWithin(roles.red, ompRedFrom, ompRedTo)
	body := ompInk{roles.fg, vscodeTextContrast}
	user := ompGround(roles.bg, roles.surface, 1, body)
	custom := ompGround(roles.bg, roles.accent, 0.10, body)
	pending := ompGround(roles.bg, roles.muted, 0.12, body)
	success := ompGround(roles.bg, variant.State.Done, 0.10, body)
	failure := ompGround(roles.bg, red, 0.12, body)
	tools := []string{roles.bg, pending, success, failure}
	cards := append(slices.Clone(tools), user, custom)

	var failed error
	lift := func(token, colour string, floor float64, grounds []string) string {
		lifted, err := liftColorAll(theme, "omp "+token, colour, grounds, floor)
		if err != nil && failed == nil {
			failed = err
		}
		return lifted
	}
	text := func(token, colour string) string { return lift(token, colour, vscodeTokenContrast, cards) }
	accent, muted, soft := text("accent", roles.accent), text("muted", roles.muted), text("soft", roles.soft)
	dim := lift("dim", mixColour(muted, roles.bg, 0.3), vscodeCommentContrast, cards)
	danger, done := text("error", red), text("success", variant.State.Done)
	yellow, blue, purple := text(ompYellow, roles.yellow), text(ompBlue, roles.blue), text(ompPurple, roles.purple)
	green, cyan, orange := text(ompGreen, roles.green), text(ompCyan, roles.cyan), text("orange", roles.orange)
	selected := ompGround(roles.bg, roles.selection, 1, body,
		ompInk{accent, vscodeTokenContrast}, ompInk{muted, vscodeCommentContrast})

	colors := map[string]string{
		"accent": accent, "border": roles.subtle, "borderAccent": accent, "borderMuted": roles.border,
		"success": done, "error": danger, "warning": yellow,
		"muted": muted, "dim": dim, ompText: roles.fg, "thinkingText": muted,

		"selectedBg": selected, "userMessageBg": user, "customMessageBg": custom, "statusLineBg": user,
		"toolPendingBg": pending, "toolSuccessBg": success, "toolErrorBg": failure,

		"assistantMessageText": roles.fg, "userMessageText": roles.fg,
		"customMessageText": roles.fg, "customMessageLabel": accent,
		"toolTitle": roles.fg, "toolOutput": soft,

		"mdHeading": accent, "mdLink": blue, "mdExtensionLink": purple, "mdLinkUrl": muted,
		"mdCode": orange, "mdCodeBlock": roles.fg, "mdCodeBlockBorder": dim,
		"mdQuote": soft, "mdQuoteBorder": roles.subtle, "mdHr": roles.subtle, "mdListBullet": accent,

		"toolDiffAdded": lift("diff added", ompHueWithin(roles.green, ompGreenFrom, ompGreenTo),
			vscodeTokenContrast, tools),
		"toolDiffRemoved": lift("diff removed", red, vscodeTokenContrast, tools),
		"toolDiffContext": muted,

		"syntaxComment": lift("comment", syntax.comment, vscodeCommentContrast, cards),
		"syntaxKeyword": text("keyword", syntax.keyword), "syntaxFunction": text("function", syntax.function),
		"syntaxVariable": roles.fg, "syntaxString": text("string", syntax.str),
		"syntaxNumber": text("number", syntax.number), "syntaxType": text("type", syntax.typ),
		"syntaxOperator":    text("operator", syntax.operator),
		"syntaxPunctuation": text("punctuation", syntax.punctuation),

		"bashMode": green, "pythonMode": blue, "btwMode": cyan,

		"statusLineSep": dim, "statusLineModel": accent, "statusLinePath": blue,
		"statusLineGitClean": done, "statusLineGitDirty": yellow, "statusLineContext": cyan,
		"statusLineSpend": orange, "statusLineStaged": done, "statusLineDirty": yellow,
		"statusLineUntracked": danger, "statusLineOutput": soft, "statusLineCost": orange,
		"statusLineSubagents": purple,
	}
	ramp, err := ompRamp(roles.muted, roles.accent, roles.bg, len(ompThinkingTokens))
	if err != nil {
		return nil, ompTerminal{}, err
	}
	for index, token := range ompThinkingTokens {
		colors[token] = ramp[index]
	}
	if failed != nil {
		return nil, ompTerminal{}, failed
	}
	agents, err := ompAgentInks(theme, []string{blue, green, yellow, purple, cyan, orange},
		[]string{accent, danger}, cards, len(ompAgentTokens))
	if err != nil {
		return nil, ompTerminal{}, err
	}
	for index, token := range ompAgentTokens {
		colors[token] = agents[index]
	}
	terminal := ompTerminal{Background: roles.bg, Foreground: roles.fg, ANSI: variant.ANSI}
	for index := 1; index < len(terminal.ANSI); index++ { // 0 is the background's own black
		terminal.ANSI[index] = text("ansi "+strconv.Itoa(index), terminal.ANSI[index])
	}
	return colors, terminal, failed
}
