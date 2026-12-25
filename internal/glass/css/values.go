package css

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// namedColors is CSS Color 4's named colors, name then hex.
const namedColors = `aliceblue f0f8ff antiquewhite faebd7 aqua 00ffff aquamarine 7fffd4 azure f0ffff
beige f5f5dc bisque ffe4c4 black 000000 blanchedalmond ffebcd blue 0000ff blueviolet 8a2be2 brown a52a2a
burlywood deb887 cadetblue 5f9ea0 chartreuse 7fff00 chocolate d2691e coral ff7f50 cornflowerblue 6495ed
cornsilk fff8dc crimson dc143c cyan 00ffff darkblue 00008b darkcyan 008b8b darkgoldenrod b8860b
darkgray a9a9a9 darkgreen 006400 darkgrey a9a9a9 darkkhaki bdb76b darkmagenta 8b008b darkolivegreen 556b2f
darkorange ff8c00 darkorchid 9932cc darkred 8b0000 darksalmon e9967a darkseagreen 8fbc8f darkslateblue 483d8b
darkslategray 2f4f4f darkslategrey 2f4f4f darkturquoise 00ced1 darkviolet 9400d3 deeppink ff1493
deepskyblue 00bfff dimgray 696969 dimgrey 696969 dodgerblue 1e90ff firebrick b22222 floralwhite fffaf0
forestgreen 228b22 fuchsia ff00ff gainsboro dcdcdc ghostwhite f8f8ff gold ffd700 goldenrod daa520
gray 808080 green 008000 greenyellow adff2f grey 808080 honeydew f0fff0 hotpink ff69b4 indianred cd5c5c
indigo 4b0082 ivory fffff0 khaki f0e68c lavender e6e6fa lavenderblush fff0f5 lawngreen 7cfc00
lemonchiffon fffacd lightblue add8e6 lightcoral f08080 lightcyan e0ffff lightgoldenrodyellow fafad2
lightgray d3d3d3 lightgreen 90ee90 lightgrey d3d3d3 lightpink ffb6c1 lightsalmon ffa07a lightseagreen 20b2aa
lightskyblue 87cefa lightslategray 778899 lightslategrey 778899 lightsteelblue b0c4de lightyellow ffffe0
lime 00ff00 limegreen 32cd32 linen faf0e6 magenta ff00ff maroon 800000 mediumaquamarine 66cdaa
mediumblue 0000cd mediumorchid ba55d3 mediumpurple 9370db mediumseagreen 3cb371 mediumslateblue 7b68ee
mediumspringgreen 00fa9a mediumturquoise 48d1cc mediumvioletred c71585 midnightblue 191970 mintcream f5fffa
mistyrose ffe4e1 moccasin ffe4b5 navajowhite ffdead navy 000080 oldlace fdf5e6 olive 808000 olivedrab 6b8e23
orange ffa500 orangered ff4500 orchid da70d6 palegoldenrod eee8aa palegreen 98fb98 paleturquoise afeeee
palevioletred db7093 papayawhip ffefd5 peachpuff ffdab9 peru cd853f pink ffc0cb plum dda0dd powderblue b0e0e6
purple 800080 rebeccapurple 663399 red ff0000 rosybrown bc8f8f royalblue 4169e1 saddlebrown 8b4513
salmon fa8072 sandybrown f4a460 seagreen 2e8b57 seashell fff5ee sienna a0522d silver c0c0c0 skyblue 87ceeb
slateblue 6a5acd slategray 708090 slategrey 708090 snow fffafa springgreen 00ff7f steelblue 4682b4 tan d2b48c
teal 008080 thistle d8bfd8 tomato ff6347 turquoise 40e0d0 violet ee82ee wheat f5deb3 white ffffff
whitesmoke f5f5f5 yellow ffff00 yellowgreen 9acd32`

var colorTable = func() map[string]color.NRGBA {
	f := strings.Fields(namedColors)
	m := make(map[string]color.NRGBA, len(f)/2+1)
	for i := 0; i+1 < len(f); i += 2 {
		c, _ := hexColor(f[i+1])
		m[f[i]] = c
	}
	m["transparent"] = color.NRGBA{}
	return m
}()

// NamedColors is how many named colors there are, transparent included.
func NamedColors() int { return len(colorTable) }

func hexColor(h string) (color.NRGBA, bool) {
	for _, c := range []byte(h) {
		if !isHex(c) {
			return color.NRGBA{}, false
		}
	}
	x := func(s string) uint8 { v, _ := strconv.ParseUint(s, 16, 8); return uint8(v) }
	d := func(c byte) uint8 { return x(string([]byte{c, c})) }
	switch len(h) {
	case 3:
		return color.NRGBA{d(h[0]), d(h[1]), d(h[2]), 255}, true
	case 4:
		return color.NRGBA{d(h[0]), d(h[1]), d(h[2]), d(h[3])}, true
	case 6:
		return color.NRGBA{x(h[0:2]), x(h[2:4]), x(h[4:6]), 255}, true
	case 8:
		return color.NRGBA{x(h[0:2]), x(h[2:4]), x(h[4:6]), x(h[6:8])}, true
	}
	return color.NRGBA{}, false
}

// parseColor reads a color value; current is currentcolor.
func parseColor(v []Token, current color.NRGBA) (color.NRGBA, bool) {
	v = trimWS(v)
	if len(v) == 0 {
		return color.NRGBA{}, false
	}
	t := v[0]
	switch t.Kind {
	case Ident:
		name := strings.ToLower(t.Value)
		if len(v) != 1 {
			return color.NRGBA{}, false
		}
		if name == "currentcolor" {
			return current, true
		}
		c, ok := colorTable[name]
		return c, ok
	case Hash:
		if len(v) != 1 {
			return color.NRGBA{}, false
		}
		return hexColor(t.Value)
	case Function:
		var args []Token
		for _, a := range v[1:] {
			if a.Kind == RParen {
				break
			}
			if a.Kind != Whitespace && a.Kind != Comma && !(a.Kind == Delim && a.Value == "/") {
				args = append(args, a)
			}
		}
		switch t.Value {
		case "rgb", "rgba":
			return rgbFunc(args)
		case "hsl", "hsla":
			return hslFunc(args)
		}
	}
	return color.NRGBA{}, false
}

func clamp01(f float64) float64 { return math.Max(0, math.Min(1, f)) }

func to8(f float64) uint8 { return uint8(math.Round(clamp01(f) * 255)) }

// alpha reads an optional alpha argument: a number 0..1 or a percentage.
func alpha(args []Token, i int) (uint8, bool) {
	if len(args) <= i {
		return 255, true
	}
	switch a := args[i]; a.Kind {
	case Number:
		return to8(a.Num), true
	case Percentage:
		return to8(a.Num / 100), true
	}
	return 0, false
}

func rgbFunc(args []Token) (color.NRGBA, bool) {
	if len(args) != 3 && len(args) != 4 {
		return color.NRGBA{}, false
	}
	var ch [3]uint8
	for i := 0; i < 3; i++ {
		switch a := args[i]; a.Kind {
		case Number:
			ch[i] = to8(a.Num / 255)
		case Percentage:
			ch[i] = to8(a.Num / 100)
		default:
			return color.NRGBA{}, false
		}
	}
	al, ok := alpha(args, 3)
	return color.NRGBA{ch[0], ch[1], ch[2], al}, ok
}

func hslFunc(args []Token) (color.NRGBA, bool) {
	if len(args) != 3 && len(args) != 4 {
		return color.NRGBA{}, false
	}
	var h float64
	switch a := args[0]; {
	case a.Kind == Number:
		h = a.Num
	case a.Kind == Dimension && a.Unit == "deg":
		h = a.Num
	case a.Kind == Dimension && a.Unit == "turn":
		h = a.Num * 360
	default:
		return color.NRGBA{}, false
	}
	if args[1].Kind != Percentage || args[2].Kind != Percentage {
		return color.NRGBA{}, false
	}
	s, l := clamp01(args[1].Num/100), clamp01(args[2].Num/100)
	h = math.Mod(math.Mod(h, 360)+360, 360) / 360
	hue := func(t float64) float64 {
		t = math.Mod(t+1, 1)
		q := l + s - l*s
		if l < 0.5 {
			q = l * (1 + s)
		}
		p := 2*l - q
		switch {
		case t < 1.0/6:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + (q-p)*(2.0/3-t)*6
		}
		return p
	}
	al, ok := alpha(args, 3)
	return color.NRGBA{to8(hue(h + 1.0/3)), to8(hue(h)), to8(hue(h - 1.0/3)), al}, ok
}

// Unit says what a Length is measured in.
type Unit uint8

const (
	Px Unit = iota
	Percent
	Auto
	None // max-width: none
)

// Length is a computed length: px, or a percentage that layout resolves
// against the containing block, or auto.
type Length struct {
	V    float64
	Unit Unit
}

// Resolve gives the length in px against base, the containing block's
// width; auto and none give def.
func (l Length) Resolve(base, def float64) float64 {
	switch l.Unit {
	case Px:
		return l.V
	case Percent:
		return l.V / 100 * base
	}
	return def
}

func px(v float64) Length { return Length{V: v} }

// lengthCtx is what relative units are relative to.
type lengthCtx struct {
	em, rem float64
	vw, vh  float64 // viewport, px
}

// maxLen keeps hostile values from overflowing layout arithmetic.
const maxLen = 1 << 20

// absLength turns one dimension token into px with em = rem = em.
func absLength(t Token, em float64) (float64, bool) {
	return lengthCtx{em: em, rem: em, vw: 1024, vh: 768}.length(t)
}

func (c lengthCtx) length(t Token) (float64, bool) {
	var v float64
	switch t.Kind {
	case Number:
		if t.Num != 0 {
			return 0, false // only 0 may go without a unit
		}
		return 0, true
	case Dimension:
		switch t.Unit {
		case "px":
			v = t.Num
		case "em":
			v = t.Num * c.em
		case "rem":
			v = t.Num * c.rem
		case "ex", "ch":
			v = t.Num * c.em / 2
		case "pt":
			v = t.Num * 96 / 72
		case "pc":
			v = t.Num * 16
		case "in":
			v = t.Num * 96
		case "cm":
			v = t.Num * 96 / 2.54
		case "mm":
			v = t.Num * 96 / 25.4
		case "q":
			v = t.Num * 96 / 101.6
		case "vw":
			v = t.Num * c.vw / 100
		case "vh":
			v = t.Num * c.vh / 100
		case "vmin":
			v = t.Num * math.Min(c.vw, c.vh) / 100
		case "vmax":
			v = t.Num * math.Max(c.vw, c.vh) / 100
		default:
			return 0, false
		}
	default:
		return 0, false
	}
	return math.Max(-maxLen, math.Min(maxLen, v)), true
}

// lengthOrPercent reads a <length-percentage>, plus auto or none when
// allowed.
func (c lengthCtx) lengthOrPercent(v []Token, auto, none bool) (Length, bool) {
	v = trimWS(v)
	if len(v) != 1 {
		return Length{}, false
	}
	t := v[0]
	if t.Kind == Ident {
		switch strings.ToLower(t.Value) {
		case "auto":
			return Length{Unit: Auto}, auto
		case "none":
			return Length{Unit: None}, none
		}
		return Length{}, false
	}
	if t.Kind == Percentage {
		return Length{V: math.Max(-maxLen, math.Min(maxLen, t.Num)), Unit: Percent}, true
	}
	f, ok := c.length(t)
	return px(f), ok
}
