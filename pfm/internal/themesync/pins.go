package themesync

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// pinKind is what a pinned value must be.
type pinKind int

const (
	// pinText is a free string: a tmux style option's value.
	pinText pinKind = iota
	// pinColour is a colour parseColor reads, written back as #rrggbb: a tmux
	// chip or @pfm-c-*/@pfm-state-* option, a Herdr token.
	pinColour
	// pinHex is a VS Code colour: #rgb, #rgba, #rrggbb or #rrggbbaa, kept as written.
	pinHex
)

// vscodeHexColour is a colour VS Code reads: 3, 4, 6 or 8 hex digits.
var vscodeHexColour = lazyregexp.MustCompile(`^#([0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// pinKeys are the keys a profile may pin on each surface, each with the kind
// of value it takes; herdrGlyphs are the tab states, each taking glyph frames
// (canonicalGlyphs).
type pinKeys struct {
	tmux, herdr, vscodeColors, vscodeChrome map[string]pinKind
	herdrGlyphs                             map[string]bool
}

// tmuxBookkeeping are the options tmuxOptions renders for the follower's own
// state, not for the theme: a pin on one would corrupt the read-back.
var tmuxBookkeeping = []string{tmuxThemeKey, tmuxGenerationKey, tmuxChipsKey, tmuxStateColourKey}

// renderedPinKeys derives the pinnable keys from the renderers themselves, by
// rendering a built-in dark theme: what a renderer emits is what can be
// pinned, so a key added to a renderer is pinnable with no second list.
func renderedPinKeys() (pinKeys, error) {
	variant, side, err := builtinVariant("dark")
	if err != nil {
		return pinKeys{}, fmt.Errorf("render the pinnable keys: %w", err)
	}
	sample := Applied{Value: "dark", Title: "dark", Side: side, Primary: variant}
	keys := pinKeys{
		tmux: map[string]pinKind{}, herdr: map[string]pinKind{}, herdrGlyphs: map[string]bool{},
		vscodeColors: map[string]pinKind{}, vscodeChrome: map[string]pinKind{},
	}
	for _, option := range tmuxOptions(sample, side, 1) {
		if slices.Contains(tmuxBookkeeping, option.Name) {
			continue
		}
		keys.tmux[option.Name] = pinText
		if _, err := parseColor(option.Value); err == nil {
			keys.tmux[option.Name] = pinColour
		}
	}
	for _, token := range variant.herdrTokens() {
		keys.herdr[token.name] = pinColour
	}
	for _, key := range herdr.TabGlyphKeys() {
		keys.herdrGlyphs[key] = true
	}
	contract := sample.vscodeContract(side, 1)
	for name := range contract.Colors {
		keys.vscodeColors[name] = pinHex
	}
	for name := range contract.Chrome {
		keys.vscodeChrome[name] = pinHex
	}
	return keys, nil
}

// canonicalPins checks every pin against the keys the renderers emit and
// returns them in the one spelling the follower stores: colours as #rrggbb,
// empty maps dropped, nil when nothing is pinned. Applied is compared against
// its state.json round trip, which drops empty maps, so a non-canonical value
// would read as a changed theme every minute. An unknown key or a bad value is
// an error naming the surface and the key.
func canonicalPins(pins *SurfacePins) (*SurfacePins, error) {
	out, dropped, err := keepPins(pins)
	if len(dropped) > 0 {
		return nil, errors.New(dropped[0])
	}
	return out, err
}

// keepPins is canonicalPins for a profile already installed: a pin naming a key
// no renderer emits (one a renderer stopped emitting after a pfm upgrade) is
// dropped and named in dropped, every other pin kept; a bad value is still an
// error. canonicalPins, the authoring check, refuses what keepPins drops.
func keepPins(pins *SurfacePins) (kept *SurfacePins, dropped []string, err error) {
	if pins == nil {
		return nil, nil, nil
	}
	keys, err := renderedPinKeys()
	if err != nil {
		return nil, nil, err
	}
	out := &SurfacePins{}
	var notes []string
	if out.Tmux, notes, err = canonicalMap("tmux", pins.Tmux, keys.tmux); err != nil {
		return nil, notes, err
	}
	dropped = append(dropped, notes...)
	if pins.Herdr != nil {
		herdrOut := &HerdrPins{}
		if herdrOut.Tokens, notes, err = canonicalMap("herdr", pins.Herdr.Tokens, keys.herdr); err != nil {
			return nil, append(dropped, notes...), err
		}
		dropped = append(dropped, notes...)
		if herdrOut.TabGlyphs, notes, err = canonicalGlyphs(
			"herdr "+herdrTabGlyphsKey, pins.Herdr.TabGlyphs, keys.herdrGlyphs,
		); err != nil {
			return nil, append(dropped, notes...), err
		}
		dropped = append(dropped, notes...)
		if len(herdrOut.Tokens) > 0 || len(herdrOut.TabGlyphs) > 0 {
			out.Herdr = herdrOut
		}
	}
	if pins.VSCode != nil {
		code := &VSCodePins{}
		colors, chrome := maps.Clone(pins.VSCode.Colors), maps.Clone(pins.VSCode.Chrome)
		// The theme itself never reaches the result, so state.json stays the
		// pins alone; only its colours for the contract's keys do.
		if theme := pins.VSCode.Theme; theme != nil {
			theme, notes = dropUnknownColours(theme)
			dropped = append(dropped, notes...)
			if err := validateVSCodeTheme(theme); err != nil {
				return nil, dropped, err
			}
			colors = foldThemePins(colors, theme.Colors, keys.vscodeColors)
			chrome = foldThemePins(chrome, theme.Colors, keys.vscodeChrome)
		}
		if code.Colors, notes, err = canonicalMap("vscode colors", colors, keys.vscodeColors); err != nil {
			return nil, append(dropped, notes...), err
		}
		dropped = append(dropped, notes...)
		if code.Chrome, notes, err = canonicalMap("vscode chrome", chrome, keys.vscodeChrome); err != nil {
			return nil, append(dropped, notes...), err
		}
		dropped = append(dropped, notes...)
		if len(code.Colors) > 0 || len(code.Chrome) > 0 {
			out.VSCode = code
		}
	}
	if len(out.Tmux) == 0 && out.Herdr == nil && out.VSCode == nil {
		return nil, dropped, nil
	}
	return out, dropped, nil
}

// dropUnknownColours is theme without the colour ids VS Code's registry
// (vscode_color_ids.txt) does not list, each named in dropped: VS Code ignores an
// id it does not know, so one a later VS Code added costs that colour, never the
// theme.
func dropUnknownColours(theme *VSCodeTheme) (kept *VSCodeTheme, dropped []string) {
	var unknown []string
	for _, key := range slices.Sorted(maps.Keys(theme.Colors)) {
		if !vscodeColorIDs()[key] {
			unknown = append(unknown, key)
			dropped = append(dropped, unknownColourNote(key))
		}
	}
	if len(unknown) == 0 {
		return theme, nil
	}
	copied := *theme
	copied.Colors = maps.Clone(theme.Colors)
	for _, key := range unknown {
		delete(copied.Colors, key)
	}
	return &copied, dropped
}

// canonicalMap checks one surface's pins in key order, so the first error is
// stable. A pin naming a key the surface renders none of is left out and named
// in dropped; any other bad pin is the error.
func canonicalMap(
	surface string,
	values map[string]string,
	allowed map[string]pinKind,
) (kept map[string]string, dropped []string, err error) {
	if len(values) == 0 {
		return nil, nil, nil
	}
	out := make(map[string]string, len(values))
	for _, key := range slices.Sorted(maps.Keys(values)) {
		kind, known := allowed[key]
		if !known {
			dropped = append(dropped, fmt.Sprintf("%s pin %q: %s renders no such key", surface, key, surface))
			continue
		}
		value := values[key]
		if strings.TrimSpace(value) == "" {
			return nil, dropped, fmt.Errorf("%s pin %q: empty value", surface, key)
		}
		switch kind {
		case pinColour:
			colour, err := parseColor(value)
			if err != nil {
				return nil, dropped, fmt.Errorf("%s pin %q: %w", surface, key, err)
			}
			value = colour.String()
		case pinHex:
			if !vscodeHexColour.MatchString(value) {
				return nil, dropped, fmt.Errorf(
					"%s pin %q: %q is not #rgb, #rgba, #rrggbb or #rrggbbaa", surface, key, value,
				)
			}
		case pinText:
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil, dropped, nil // an all-dropped map is none, as state.json round-trips it
	}
	return out, dropped, nil
}

// canonicalGlyphs checks the tab glyph pins in key order, each state's
// frames herdr.ValidTabStateFrames, an error naming the key and the frame index.
func canonicalGlyphs(
	surface string,
	values map[string]herdr.TabFrames,
	allowed map[string]bool,
) (kept map[string]herdr.TabFrames, dropped []string, err error) {
	if len(values) == 0 {
		return nil, nil, nil
	}
	out := make(map[string]herdr.TabFrames, len(values))
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if !allowed[key] {
			dropped = append(dropped, fmt.Sprintf("%s pin %q: %s renders no such key", surface, key, surface))
			continue
		}
		if err := herdr.ValidTabStateFrames(key, values[key]); err != nil {
			return nil, dropped, fmt.Errorf("%s pin %q: %w", surface, key, err)
		}
		out[key] = slices.Clone(values[key])
	}
	if len(out) == 0 {
		return nil, dropped, nil
	}
	return out, dropped, nil
}

// validatePins is canonicalPins' verdict alone: ParseProfile refuses a
// profile whose pins name a key no renderer emits or hold a bad value.
func validatePins(pins *SurfacePins) error {
	_, err := canonicalPins(pins)
	return err
}

// tmuxPins, herdrPins and vscodePins are one surface's pins; nil-safe, so a
// theme with no pins renders as before.
func tmuxPins(pins *SurfacePins) map[string]string {
	if pins == nil {
		return nil
	}
	return pins.Tmux
}

func herdrPins(pins *SurfacePins) map[string]string {
	if pins == nil || pins.Herdr == nil {
		return nil
	}
	return pins.Herdr.Tokens
}

func vscodePins(pins *SurfacePins) VSCodePins {
	if pins == nil || pins.VSCode == nil {
		return VSCodePins{}
	}
	return *pins.VSCode
}

// overlayPins lays pins over the values a renderer derived, key by key; a pin
// for a key the renderer did not emit is ignored.
func overlayPins(values, pins map[string]string) {
	for key, pin := range pins {
		if _, emitted := values[key]; emitted {
			values[key] = pin
		}
	}
}

// pinSource is a custom theme's pins and the profile file they came from; file
// is empty when the theme has no profile file.
type pinSource struct {
	pins *SurfacePins
	file string
	at   time.Time
	// notes name the pins dropped for a key no renderer emits any more.
	notes []string
}

// profilePins reads the pins of the profile a `custom:{name}` value names, at
// ProfilePath. Any other value, or a profile file that does not exist, has no
// pins. A file that exists and cannot be read, parsed or validated is an error
// naming it: pins never silently fall away.
func profilePins(home, value string) (pinSource, error) {
	name, custom := strings.CutPrefix(value, customPrefix)
	if !custom {
		return pinSource{}, nil
	}
	if name == "" || strings.ContainsAny(name, `/\`) {
		return pinSource{}, fmt.Errorf(
			"theme profile %q: the name is empty or holds a path separator (a profile is a file directly in %s)",
			name, ProfileDir(home),
		)
	}
	path := ProfilePath(home, name)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return pinSource{}, nil
	}
	if err != nil {
		return pinSource{}, fmt.Errorf("theme profile %s: %w", path, err)
	}
	// A FIFO or device in place of the file would block the read while the
	// follower holds the theme lock.
	if !info.Mode().IsRegular() {
		return pinSource{}, fmt.Errorf("theme profile %s: not a regular file (%s)", path, info.Mode().Type())
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return pinSource{}, nil
	}
	if err != nil {
		return pinSource{}, fmt.Errorf("theme profile %s: %w", path, err)
	}
	profile, err := decodeProfile(content, false)
	if err != nil {
		return pinSource{}, fmt.Errorf("theme profile %s: %w", path, err)
	}
	pins, dropped, err := keepPins(profile.Surfaces)
	if err != nil {
		return pinSource{}, fmt.Errorf("theme profile %s: %w", path, err)
	}
	var notes []string
	for _, note := range unknownOverrideNotes(profile) {
		notes = append(notes, "profile "+path+": "+note)
	}
	for _, note := range dropped {
		notes = append(notes, "profile "+path+": "+note+" (dropped)")
	}
	return pinSource{pins: pins, file: path, at: info.ModTime(), notes: notes}, nil
}
