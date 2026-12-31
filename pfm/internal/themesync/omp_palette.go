package themesync

import (
	"cmp"
	"math"
	"slices"
)

// ompInk is a text colour and the contrast a ground must leave it.
type ompInk struct {
	colour string
	floor  float64
}

// ompGround is tint mixed into background at weight, or at the strongest
// share of it on which every ink still reads at its floor; background itself
// when no share does.
func ompGround(background, tint string, weight float64, inks ...ompInk) string {
	const shares = 20
	for step := range shares {
		ground := mixColour(background, tint, weight*(1-float64(step)/shares))
		if !slices.ContainsFunc(inks, func(ink ompInk) bool { return ompContrast(ink.colour, ground) < ink.floor }) {
			return ground
		}
	}
	return background
}

// ompContrast is contrastRatio over spelled colours; one that does not parse
// reads on nothing (0), and the lift every token goes through names it.
func ompContrast(a, b string) float64 {
	left, errLeft := parseColor(a)
	right, errRight := parseColor(b)
	if errLeft != nil || errRight != nil {
		return 0
	}
	return contrastRatio(left, right)
}

// The hues, in hsl's sextants, a reader calls red and green, and the
// saturation under which a colour reads as grey. A diff's two colours are held
// inside them: a theme may well name an orange its red or a lime its green.
const (
	ompRedFrom, ompRedTo     = 5.75, 0.2
	ompGreenFrom, ompGreenTo = 1.5, 2.67
	ompHueSaturation         = 0.4
)

// ompHueWithin is colour with its hue moved to the nearer end of the arc
// from..to (clockwise, so an arc may cross 0) when it lies outside, and enough
// saturation to show it.
func ompHueWithin(colour string, from, to float64) string {
	parsed, err := parseColor(colour)
	if err != nil {
		return colour // the lift that follows names it
	}
	hue, saturation, lightness := parsed.hsl()
	arc, past := math.Mod(to-from+6, 6), math.Mod(hue-from+6, 6)
	if past <= arc && saturation >= ompHueSaturation {
		return colour
	}
	if past > arc {
		hue = from
		if past-arc < 6-past {
			hue = to
		}
	}
	return hslColor(hue, math.Max(saturation, ompHueSaturation), lightness).String()
}

// ompRamp is count colours from quiet to loud over background: the hue moves
// evenly from one to the other while the contrast climbs by equal ratios from
// stateContrast to vscodeTextContrast, so each step stands out more than the
// one before it on a dark and on a light background alike.
func ompRamp(quiet, loud, background string, count int) ([]string, error) {
	ground, err := parseColor(background)
	if err != nil {
		return nil, err
	}
	light := relativeLuminance(ground) > blackWhiteCrossover
	ramp := make([]string, count)
	for index := range ramp {
		share := float64(index) / float64(count-1)
		mixed, err := parseColor(mixColour(quiet, loud, share))
		if err != nil {
			return nil, err
		}
		hue, saturation, _ := mixed.hsl()
		target := stateContrast * math.Pow(vscodeTextContrast/stateContrast, share)
		var colour rgb
		for step := 0; step <= 200; step++ {
			lightness := float64(step) / 200
			if light {
				lightness = 1 - lightness
			}
			colour = hslColor(hue, saturation, lightness)
			beyond := relativeLuminance(colour) > relativeLuminance(ground)
			if beyond != light && contrastRatio(colour, ground) >= target {
				break
			}
		}
		ramp[index] = colour.String()
	}
	return ramp, nil
}

// ompApart is the least OKLab distance two agent names keep from each other,
// from the accent (the main agent's name) and from the error red: the one omp
// holds the colours it picks itself to.
const ompApart = 0.10

// ompAgentInks picks count colours for agent names, mutually distinct and
// clear of every colour in avoid and of red: the theme's own hues in order,
// each kept when it stands ompApart from all before it, then the colours of a
// hue wheel, the farthest from everything chosen first. Every one is lifted to
// the token floor on grounds; hues already are.
func ompAgentInks(theme string, hues, avoid, grounds []string, count int) ([]string, error) {
	taken := make([][3]float64, 0, len(avoid)+count)
	for _, colour := range avoid {
		parsed, err := parseColor(colour)
		if err != nil {
			return nil, err
		}
		taken = append(taken, ompOKLab(parsed))
	}
	inks := make([]string, 0, count)
	take := func(colour rgb) {
		inks = append(inks, colour.String())
		taken = append(taken, ompOKLab(colour))
	}
	for _, hue := range hues {
		colour, err := parseColor(hue)
		if err != nil {
			return nil, err
		}
		if len(inks) < count && !ompReddish(colour) && ompNearest(colour, taken) >= ompApart {
			take(colour)
		}
	}
	if len(inks) == count {
		return inks, nil
	}
	var wheel []rgb
	for quarter := 2; quarter <= 22; quarter++ { // 30° to 330° in 15° steps: red is left out
		for _, lightness := range []float64{0.35, 0.5, 0.65, 0.8} {
			colour := hslColor(float64(quarter)/4, 0.7, lightness).String()
			lifted, err := liftColorAll(theme, "omp subagent", colour, grounds, vscodeTokenContrast)
			if err != nil {
				return nil, err
			}
			parsed, err := parseColor(lifted)
			if err != nil {
				return nil, err
			}
			wheel = append(wheel, parsed)
		}
	}
	for len(inks) < count {
		take(slices.MaxFunc(wheel, func(a, b rgb) int {
			return cmp.Compare(ompNearest(a, taken), ompNearest(b, taken))
		}))
	}
	return inks, nil
}

// ompReddish says whether a colour's hue lies within about 20° of red.
func ompReddish(colour rgb) bool {
	hue, _, _ := colour.hsl()
	return hue >= 5.6 || hue <= 0.3
}

// ompNearest is a colour's OKLab distance to the closest of taken.
func ompNearest(colour rgb, taken [][3]float64) float64 {
	lab, nearest := ompOKLab(colour), math.Inf(1)
	for _, other := range taken {
		l, a, b := lab[0]-other[0], lab[1]-other[1], lab[2]-other[2]
		nearest = math.Min(nearest, math.Sqrt(times(l, l)+times(a, a)+times(b, b)))
	}
	return nearest
}

// ompOKLab is a colour in OKLab, where equal distances look equally far apart.
func ompOKLab(colour rgb) [3]float64 {
	linear := func(channel uint8) float64 {
		value := float64(channel) / 255
		if value <= 0.04045 {
			return value / 12.92
		}
		return math.Pow((value+0.055)/1.055, 2.4)
	}
	r, g, b := linear(colour.red), linear(colour.green), linear(colour.blue)
	l := math.Cbrt(times(0.4122214708, r) + times(0.5363325363, g) + times(0.0514459929, b))
	m := math.Cbrt(times(0.2119034982, r) + times(0.6806995451, g) + times(0.1073969566, b))
	s := math.Cbrt(times(0.0883024619, r) + times(0.2817188376, g) + times(0.6299787005, b))
	return [3]float64{
		times(0.2104542553, l) + times(0.7936177850, m) - times(0.0040720468, s),
		times(1.9779984951, l) - times(2.4285922050, m) + times(0.4505937099, s),
		times(0.0259040371, l) + times(0.7827717662, m) - times(0.8086757660, s),
	}
}
