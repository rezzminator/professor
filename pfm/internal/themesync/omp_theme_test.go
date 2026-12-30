package themesync

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// ompRequired are the colour tokens omp's theme reference lists as required:
// one missing and omp refuses the file.
const ompRequired = `accent border borderAccent borderMuted success error warning muted dim text thinkingText
selectedBg userMessageBg customMessageBg toolPendingBg toolSuccessBg toolErrorBg statusLineBg
userMessageText customMessageText customMessageLabel toolTitle toolOutput
mdHeading mdLink mdLinkUrl mdCode mdCodeBlock mdCodeBlockBorder mdQuote mdQuoteBorder mdHr mdListBullet
toolDiffAdded toolDiffRemoved toolDiffContext syntaxComment syntaxKeyword syntaxFunction syntaxVariable syntaxString
syntaxNumber syntaxType syntaxOperator syntaxPunctuation
thinkingOff thinkingMinimal thinkingLow thinkingMedium thinkingHigh thinkingXhigh bashMode pythonMode
statusLineSep statusLineModel statusLinePath statusLineGitClean statusLineGitDirty statusLineContext statusLineSpend
statusLineStaged statusLineDirty statusLineUntracked statusLineOutput statusLineCost statusLineSubagents`

// ompOptional are the optional tokens the theme sets as well.
const ompOptional = `assistantMessageText thinkingMax btwMode mdExtensionLink
subagent1 subagent2 subagent3 subagent4 subagent5 subagent6`

// ompVariants are every side pfm can apply: Claude's built-ins and every
// shipped theme.
func ompVariants(t *testing.T) map[string]Applied {
	t.Helper()
	variants := map[string]Applied{}
	add := func(name, base string, overrides map[string]string) {
		tokens, side, _ := customPalette(base, overrides)
		variants[name] = Applied{Value: name, Side: side, Primary: try(deriveVariant(name, tokens))(t)}
	}
	for base := range builtinThemes() {
		add(base, base, map[string]string{})
	}
	for _, dir := range try(filepath.Glob(filepath.Join(shippedThemesDir, "*", "claude.json")))(t) {
		stem := filepath.Base(filepath.Dir(dir))
		var theme struct {
			Base      string            `json:"base"`
			Overrides map[string]string `json:"overrides"`
		}
		noErr(t, json.Unmarshal([]byte(shippedClaudeTheme(t, stem)), &theme))
		add(CustomValue(stem), theme.Base, theme.Overrides)
	}
	return variants
}

func ompDocument(t *testing.T, applied Applied) ompThemeDocument {
	t.Helper()
	var document ompThemeDocument
	noErr(t, json.Unmarshal(try(ompThemeRender(applied, applied.Side, 7))(t), &document))
	return document
}

var ompHex = lazyregexp.MustCompile(`^#[0-9a-f]{6}$`)

// Every theme, dark and light, renders a whole omp theme: exactly the tokens
// its theme reference names, each a colour, text readable wherever it is drawn, quiet cards, a
// green and a red diff, a climbing thinking ramp and six agent names apart.
func TestEveryThemeRendersAReadableOmpTheme(t *testing.T) {
	t.Parallel() // read-only over the shipped themes; no process state
	variants := ompVariants(t)
	if len(variants) <= len(builtinThemes()) {
		t.Fatalf("no shipped theme among %d variants: the gate below would judge too little", len(variants))
	}
	want := slices.Sorted(slices.Values(strings.Fields(ompRequired + " " + ompOptional)))
	for name, applied := range variants {
		t.Run(name, func(t *testing.T) {
			document := ompDocument(t, applied)
			if document.Name != "professor" {
				t.Errorf("name = %q, want professor", document.Name)
			}
			colors := document.Colors
			if got := slices.Sorted(maps.Keys(colors)); !slices.Equal(got, want) {
				t.Fatalf("tokens = %q\nwant %q", got, want)
			}
			every := maps.Clone(colors)
			every["terminal.background"] = document.Terminal.Background
			every["terminal.foreground"] = document.Terminal.Foreground
			for index, colour := range document.Terminal.ANSI {
				every["terminal.ansi "+string(rune('a'+index))] = colour
			}
			for token, colour := range every {
				if !ompHex.MatchString(colour) {
					t.Fatalf("%s = %q, want #rrggbb", token, colour)
				}
			}
			wantOmpReadable(t, document)
			for _, token := range []string{"toolPendingBg", "toolSuccessBg", "toolErrorBg", "customMessageBg"} {
				if got := ratio(t, colors[token], document.Terminal.Background); got > 1.5 {
					t.Errorf("%s %s stands %.2f off the background: a block, not a tint", token, colors[token], got)
				}
			}
			added, removed := try(parseColor(colors["toolDiffAdded"]))(t), try(parseColor(colors["toolDiffRemoved"]))(t)
			if added.green <= added.red || added.green <= added.blue {
				t.Errorf("toolDiffAdded %s is not green", added)
			}
			if removed.red <= removed.green || removed.red <= removed.blue {
				t.Errorf("toolDiffRemoved %s is not red", removed)
			}
			last := 1.0
			for _, token := range ompThinkingTokens {
				got := ratio(t, colors[token], document.Terminal.Background)
				if got <= last {
					t.Errorf("%s %s stands out %.2f, the level before it %.2f", token, colors[token], got, last)
				}
				last = got
			}
			var agents []string
			for _, token := range ompAgentTokens {
				agents = append(agents, colors[token])
			}
			wantApart(t, agents, []string{colors["accent"], colors["error"]})
		})
	}
}

// wantOmpReadable measures every text token on each background omp draws it
// on: 4.5:1, 3.5:1 for what sits back.
func wantOmpReadable(t *testing.T, document ompThemeDocument) {
	t.Helper()
	colors := document.Colors
	tools := []string{
		document.Terminal.Background, colors["toolPendingBg"], colors["toolSuccessBg"], colors["toolErrorBg"],
	}
	cards := append(slices.Clone(tools), colors["userMessageBg"], colors["customMessageBg"], colors["statusLineBg"])
	measure := func(token, colour string, floor float64, grounds ...string) {
		for _, ground := range grounds {
			if got := ratio(t, colour, ground); got < floor {
				t.Errorf("%s %s on %s: contrast %.2f < %.1f", token, colour, ground, got, floor)
			}
		}
	}
	for token, colour := range colors {
		switch {
		case strings.HasSuffix(token, "Bg"), strings.HasPrefix(token, "border"), strings.HasPrefix(token, "thinking") &&
			token != "thinkingText", token == "mdHr", token == "mdQuoteBorder": // drawn as fills and lines
		case strings.HasPrefix(token, "toolDiff"):
			measure(token, colour, vscodeTokenContrast, tools...)
		case token == "dim", token == "mdCodeBlockBorder", token == "statusLineSep", token == "syntaxComment":
			measure(token, colour, vscodeCommentContrast, cards...)
		default:
			measure(token, colour, vscodeTokenContrast, cards...)
		}
	}
	measure("assistantMessageText", colors["assistantMessageText"], vscodeTextContrast, document.Terminal.Background)
	measure("text", colors["text"], vscodeTokenContrast, colors["selectedBg"])
	measure("accent", colors["accent"], vscodeTokenContrast, colors["selectedBg"])
	measure("muted", colors["muted"], vscodeCommentContrast, colors["selectedBg"])
	for index, colour := range document.Terminal.ANSI[1:] {
		measure("terminal.ansi "+string(rune('b'+index)), colour, vscodeTokenContrast, document.Terminal.Background)
	}
}

func TestOmpThemeOfTokyoNight(t *testing.T) {
	document := ompDocument(t, ompVariants(t)["custom:tokyo-night"])
	wantValues(t, "tokyo-night", document.Colors, map[string]string{
		"accent": "#c95cff", "text": "#ff9ed6", "toolPendingBg": "#1c1b2c", "toolSuccessBg": "#0e2728",
		"toolErrorBg": "#2c1524", "userMessageBg": "#221634", "toolDiffAdded": "#00ffa3", "toolDiffRemoved": "#ff3d6e",
		"thinkingOff": "#62569c", "thinkingMax": "#d278ff",
		"subagent1": "#2d9bff", "subagent2": "#00ffa3", "subagent3": "#ffd23f",
	})
}

// An auto theme draws the side the system shows, and the file carries its
// generation where omp's own validation accepts it: as a colour.
func TestOmpThemeSideAndGeneration(t *testing.T) {
	variants := ompVariants(t)
	light := variants["light"].Primary
	auto := Applied{Value: "auto", Auto: true, Side: Dark, Primary: variants["dark"].Primary, Alternate: &light}
	for appearance, want := range map[Appearance]string{Dark: "#000000", Light: "#ffffff"} {
		content := try(ompThemeRender(auto, appearance, 4711))(t)
		var document ompThemeDocument
		noErr(t, json.Unmarshal(content, &document))
		if document.Terminal.Background != want || !ompHex.MatchString(document.Vars[ompGenerationVar]) {
			t.Errorf("%s side = background %s vars %v, want %s and a colour",
				appearance, document.Terminal.Background, document.Vars, want)
		}
		if got := ompThemeGeneration(content); got != 4711 {
			t.Errorf("generation read back = %d, want 4711", got)
		}
	}
	for _, foreign := range []string{"{", `{"name":"professor"}`, `{"vars":{"pfmGeneration":"blue"}}`} {
		if got := ompThemeGeneration([]byte(foreign)); got != 0 {
			t.Errorf("generation of %s = %d, want 0", foreign, got)
		}
	}
	if _, err := ompThemeRender(Applied{Value: "x"}, Dark, 1); err == nil {
		t.Error("a theme with no colours rendered")
	}
}
