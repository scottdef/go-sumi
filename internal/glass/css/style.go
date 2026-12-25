package css

import (
	"image/color"
	"math"
	"strings"
)

// Display is the computed display. flex and grid compute to Block and
// inline-flex to InlineBlock: glass lays them out as ordinary flow.
type Display uint8

const (
	Inline Display = iota
	Block
	ListItem
	InlineBlock
	Table
	TableRowGroup
	TableHeaderGroup
	TableFooterGroup
	TableRow
	TableCell
	TableCaption
	TableColumn
	TableColumnGroup
	DisplayNone
)

// Family is the generic family a font-family list falls to; glass has one
// face per family.
type Family uint8

const (
	SansSerif Family = iota
	Serif
	Monospace
)

type Align uint8

const (
	AlignStart Align = iota // left, for sumi's left-to-right text
	AlignRight
	AlignCenter
	AlignJustify
)

type WhiteSpace uint8

const (
	WSNormal WhiteSpace = iota
	WSNoWrap
	WSPre
	WSPreWrap
	WSPreLine
)

// Decoration is a set of text-decoration lines.
type Decoration uint8

const (
	Underline Decoration = 1 << iota
	LineThrough
	Overline
)

type ListStyle uint8

const (
	Disc ListStyle = iota
	Circle
	Square
	Decimal
	DecimalLeadingZero
	LowerAlpha
	UpperAlpha
	LowerRoman
	UpperRoman
	ListNone
)

type VAlign uint8

const (
	Baseline VAlign = iota
	Sub
	Super
	Top
	Middle
	Bottom
	TextTop
	TextBottom
)

type BorderStyle uint8

const (
	BorderNone BorderStyle = iota
	BorderHidden
	BorderSolid
	BorderDashed
	BorderDotted
	BorderDouble
	BorderGroove
	BorderRidge
	BorderInset
	BorderOutset
)

type Transform uint8

const (
	TransformNone Transform = iota
	Uppercase
	Lowercase
	Capitalize
)

// Style is one element's computed style. Sides are top, right, bottom,
// left.
type Style struct {
	Display    Display
	Color      color.NRGBA
	Background color.NRGBA

	FontSize   float64 // px
	FontWeight int     // 100..900
	Italic     bool
	Family     Family
	LineHeight float64 // px
	lineNum    float64 // a unitless line-height, which inherits as a factor; -1 is normal

	TextAlign     Align
	WhiteSpace    WhiteSpace
	Decoration    Decoration // own lines plus those propagated from ancestors
	ListStyle     ListStyle
	VerticalAlign VAlign
	Transform     Transform
	Hidden        bool // visibility: hidden or collapse

	Margin      [4]Length // may be Auto
	Padding     [4]Length
	BorderWidth [4]float64 // 0 where the style is none or hidden
	BorderStyle [4]BorderStyle
	BorderColor [4]color.NRGBA

	Width, MinWidth, MaxWidth, Height Length

	BorderCollapse bool
	BorderSpacing  float64
}

// The longhand properties glass computes, in cascade order.
type prop uint8

const (
	pDisplay prop = iota
	pColor        // before everything that may say currentcolor
	pFontSize
	pFontWeight
	pFontStyle
	pFontFamily
	pLineHeight
	pBackground
	pTextAlign
	pWhiteSpace
	pDecoration
	pListStyle
	pVerticalAlign
	pTransform
	pVisibility
	pMarginTop
	pMarginRight
	pMarginBottom
	pMarginLeft
	pPaddingTop
	pPaddingRight
	pPaddingBottom
	pPaddingLeft
	pBorderTopStyle
	pBorderRightStyle
	pBorderBottomStyle
	pBorderLeftStyle
	pBorderTopWidth
	pBorderRightWidth
	pBorderBottomWidth
	pBorderLeftWidth
	pBorderTopColor
	pBorderRightColor
	pBorderBottomColor
	pBorderLeftColor
	pWidth
	pMinWidth
	pMaxWidth
	pHeight
	pBorderCollapse
	pBorderSpacing
	numProps
)

var longhands = map[string]prop{
	"display": pDisplay, "color": pColor, "font-size": pFontSize, "font-weight": pFontWeight,
	"font-style": pFontStyle, "font-family": pFontFamily, "line-height": pLineHeight,
	"background-color": pBackground, "text-align": pTextAlign, "white-space": pWhiteSpace,
	"text-decoration-line": pDecoration, "list-style-type": pListStyle, "vertical-align": pVerticalAlign,
	"text-transform": pTransform, "visibility": pVisibility,
	"margin-top": pMarginTop, "margin-right": pMarginRight, "margin-bottom": pMarginBottom, "margin-left": pMarginLeft,
	"padding-top": pPaddingTop, "padding-right": pPaddingRight, "padding-bottom": pPaddingBottom, "padding-left": pPaddingLeft,
	"border-top-style": pBorderTopStyle, "border-right-style": pBorderRightStyle,
	"border-bottom-style": pBorderBottomStyle, "border-left-style": pBorderLeftStyle,
	"border-top-width": pBorderTopWidth, "border-right-width": pBorderRightWidth,
	"border-bottom-width": pBorderBottomWidth, "border-left-width": pBorderLeftWidth,
	"border-top-color": pBorderTopColor, "border-right-color": pBorderRightColor,
	"border-bottom-color": pBorderBottomColor, "border-left-color": pBorderLeftColor,
	"width": pWidth, "min-width": pMinWidth, "max-width": pMaxWidth, "height": pHeight,
	"border-collapse": pBorderCollapse, "border-spacing": pBorderSpacing,
	// Logical properties, for left-to-right horizontal text.
	"margin-block-start": pMarginTop, "margin-block-end": pMarginBottom,
	"margin-inline-start": pMarginLeft, "margin-inline-end": pMarginRight,
	"padding-block-start": pPaddingTop, "padding-block-end": pPaddingBottom,
	"padding-inline-start": pPaddingLeft, "padding-inline-end": pPaddingRight,
}

var inherited = [numProps]bool{
	pColor: true, pFontSize: true, pFontWeight: true, pFontStyle: true, pFontFamily: true,
	pLineHeight: true, pTextAlign: true, pWhiteSpace: true, pListStyle: true, pTransform: true,
	pVisibility: true, pBorderCollapse: true, pBorderSpacing: true,
}

var initialTok = []Token{{Kind: Ident, Value: "initial"}}

// longhandsOf expands d and validates every longhand it sets. A
// shorthand with any invalid part is invalid whole, as CSS says; nil
// means the declaration is dropped.
func longhandsOf(d Decl) []longVal {
	var out []longVal
	bad := false
	expand(d, func(p prop, v []Token) {
		if !validValue(p, v) {
			bad = true
		}
		out = append(out, longVal{p, v})
	})
	if bad {
		return nil
	}
	return out
}

// validValue reports whether v parses for p. Validity never depends on
// the element, so a scratch style will do.
func validValue(p prop, v []Token) bool {
	if len(v) == 1 && v[0].Kind == Ident {
		switch strings.ToLower(v[0].Value) {
		case "inherit", "initial", "unset", "revert":
			return true
		}
	}
	s, parent := initial(), initial()
	return s.apply(p, v, &parent, 16, Media{Width: 1024, Height: 768})
}

// expand turns one declaration into longhand values, calling set for
// each. A shorthand resets the longhands it names but leaves out to their
// initial values, as CSS says.
func expand(d Decl, set func(prop, []Token)) {
	v := d.Value
	if p, ok := longhands[d.Name]; ok {
		set(p, v)
		return
	}
	if len(v) == 1 && v[0].Kind == Ident {
		switch strings.ToLower(v[0].Value) {
		case "inherit", "initial", "unset", "revert":
			for _, p := range shorthandProps(d.Name) {
				set(p, v)
			}
			return
		}
	}
	words := fields(v)
	switch d.Name {
	case "margin":
		fourSides(words, pMarginTop, set)
	case "padding":
		fourSides(words, pPaddingTop, set)
	case "border-width":
		fourSides(words, pBorderTopWidth, set)
	case "border-style":
		fourSides(words, pBorderTopStyle, set)
	case "border-color":
		fourSides(words, pBorderTopColor, set)
	case "border":
		w, s, c := borderParts(words)
		for i := prop(0); i < 4; i++ {
			set(pBorderTopWidth+i, w)
			set(pBorderTopStyle+i, s)
			set(pBorderTopColor+i, c)
		}
	case "border-top", "border-right", "border-bottom", "border-left":
		i := map[string]prop{"border-top": 0, "border-right": 1, "border-bottom": 2, "border-left": 3}[d.Name]
		w, s, c := borderParts(words)
		set(pBorderTopWidth+i, w)
		set(pBorderTopStyle+i, s)
		set(pBorderTopColor+i, c)
	case "margin-inline", "padding-inline", "margin-block", "padding-block":
		base := map[string]prop{"margin-inline": pMarginTop, "padding-inline": pPaddingTop,
			"margin-block": pMarginTop, "padding-block": pPaddingTop}[d.Name]
		a, b := prop(3), prop(1) // left, right
		if strings.HasSuffix(d.Name, "block") {
			a, b = 0, 2
		}
		if len(words) == 1 || len(words) == 2 {
			set(base+a, words[0])
			set(base+b, words[len(words)-1])
		}
	case "background":
		// Only the color: glass paints no background images.
		c := initialTok
		for _, w := range words {
			if _, ok := parseColor(w, color.NRGBA{}); ok {
				c = w
			}
		}
		set(pBackground, c)
	case "list-style":
		t := initialTok
		for _, w := range words {
			if len(w) == 1 && w[0].Kind == Ident {
				if _, ok := listStyles[strings.ToLower(w[0].Value)]; ok {
					t = w
				}
			}
		}
		set(pListStyle, t)
	case "text-decoration":
		var lines []Token
		for _, w := range words {
			if len(w) == 1 && w[0].Kind == Ident {
				switch strings.ToLower(w[0].Value) {
				case "underline", "line-through", "overline", "none":
					lines = append(lines, w[0], Token{Kind: Whitespace})
				}
			}
		}
		if lines == nil {
			lines = initialTok
		}
		set(pDecoration, trimWS(lines))
	case "font":
		fontShorthand(words, set)
	case "inset", "overflow", "float", "position", "flex", "grid", "transition", "animation":
		// Known, deliberately not laid out.
	}
}

func shorthandProps(name string) []prop {
	side := func(base prop) []prop { return []prop{base, base + 1, base + 2, base + 3} }
	switch name {
	case "margin":
		return side(pMarginTop)
	case "padding":
		return side(pPaddingTop)
	case "border-width":
		return side(pBorderTopWidth)
	case "border-style":
		return side(pBorderTopStyle)
	case "border-color":
		return side(pBorderTopColor)
	case "border":
		return append(append(side(pBorderTopWidth), side(pBorderTopStyle)...), side(pBorderTopColor)...)
	case "background":
		return []prop{pBackground}
	case "list-style":
		return []prop{pListStyle}
	case "text-decoration":
		return []prop{pDecoration}
	case "font":
		return []prop{pFontStyle, pFontWeight, pFontSize, pLineHeight, pFontFamily}
	}
	return nil
}

// fields splits a value at top-level whitespace into component groups.
func fields(v []Token) [][]Token {
	var out [][]Token
	depth, start := 0, -1
	for i, t := range v {
		switch t.Kind {
		case Function, LParen, LBracket:
			depth++
		case RParen, RBracket:
			depth--
		}
		if t.Kind == Whitespace && depth == 0 {
			if start >= 0 {
				out = append(out, v[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, v[start:])
	}
	return out
}

func fourSides(w [][]Token, base prop, set func(prop, []Token)) {
	var t, r, b, l []Token
	switch len(w) {
	case 1:
		t, r, b, l = w[0], w[0], w[0], w[0]
	case 2:
		t, r, b, l = w[0], w[1], w[0], w[1]
	case 3:
		t, r, b, l = w[0], w[1], w[2], w[1]
	case 4:
		t, r, b, l = w[0], w[1], w[2], w[3]
	default:
		return
	}
	set(base, t)
	set(base+1, r)
	set(base+2, b)
	set(base+3, l)
}

func borderParts(words [][]Token) (w, s, c []Token) {
	w, s, c = initialTok, initialTok, initialTok
	for _, x := range words {
		if len(x) == 1 && x[0].Kind == Ident {
			if _, ok := borderStyles[strings.ToLower(x[0].Value)]; ok {
				s = x
				continue
			}
			if _, ok := borderWidths[strings.ToLower(x[0].Value)]; ok {
				w = x
				continue
			}
		}
		if _, ok := parseColor(x, color.NRGBA{}); ok {
			c = x
			continue
		}
		if len(x) == 1 && (x[0].Kind == Dimension || x[0].Kind == Number && x[0].Num == 0) {
			w = x
		}
	}
	return
}

// fontShorthand: [style || weight || variant]? size[/line-height]? family.
func fontShorthand(words [][]Token, set func(prop, []Token)) {
	style, weight, lh := initialTok, initialTok, initialTok
	i := 0
	for ; i < len(words); i++ {
		w := words[i]
		if len(w) != 1 {
			break
		}
		t := w[0]
		if t.Kind == Ident {
			switch strings.ToLower(t.Value) {
			case "italic", "oblique":
				style = w
				continue
			case "bold", "bolder", "lighter":
				weight = w
				continue
			case "normal", "small-caps":
				continue
			}
		}
		if t.Kind == Number && t.Int && t.Num >= 1 && t.Num <= 1000 {
			weight = w
			continue
		}
		break
	}
	if i >= len(words) {
		return // no size: invalid, so the declaration is dropped
	}
	size := words[i]
	// size may carry "/line-height" in the same group or the next ones.
	for k, t := range size {
		if t.Kind == Delim && t.Value == "/" {
			lh, size = size[k+1:], size[:k]
			break
		}
	}
	i++
	if len(lh) == 1 && lh[0].Kind == Ident && lh[0].Value == "initial" && i < len(words) && len(words[i]) > 0 && words[i][0].Kind == Delim && words[i][0].Value == "/" {
		if rest := words[i][1:]; len(rest) > 0 {
			lh = rest
			i++
		} else if i+1 < len(words) {
			lh = words[i+1]
			i += 2
		}
	}
	if len(size) == 0 || i >= len(words) {
		return
	}
	var fam []Token
	for _, w := range words[i:] {
		fam = append(append(fam, w...), Token{Kind: Whitespace})
	}
	set(pFontStyle, style)
	set(pFontWeight, weight)
	set(pFontSize, size)
	set(pLineHeight, lh)
	set(pFontFamily, trimWS(fam))
}

var (
	displays = map[string]Display{"inline": Inline, "block": Block, "list-item": ListItem,
		"inline-block": InlineBlock, "table": Table, "inline-table": Table,
		"table-row-group": TableRowGroup, "table-header-group": TableHeaderGroup,
		"table-footer-group": TableFooterGroup, "table-row": TableRow, "table-cell": TableCell,
		"table-caption": TableCaption, "table-column": TableColumn, "table-column-group": TableColumnGroup,
		"none": DisplayNone, "flex": Block, "grid": Block, "flow-root": Block, "inline-flex": InlineBlock,
		"inline-grid": InlineBlock, "contents": Inline, "flow": Block}
	listStyles = map[string]ListStyle{"disc": Disc, "circle": Circle, "square": Square, "decimal": Decimal,
		"decimal-leading-zero": DecimalLeadingZero, "lower-alpha": LowerAlpha, "lower-latin": LowerAlpha,
		"upper-alpha": UpperAlpha, "upper-latin": UpperAlpha, "lower-roman": LowerRoman,
		"upper-roman": UpperRoman, "none": ListNone}
	borderStyles = map[string]BorderStyle{"none": BorderNone, "hidden": BorderHidden, "solid": BorderSolid,
		"dashed": BorderDashed, "dotted": BorderDotted, "double": BorderDouble, "groove": BorderGroove,
		"ridge": BorderRidge, "inset": BorderInset, "outset": BorderOutset}
	borderWidths = map[string]float64{"thin": 1, "medium": 3, "thick": 5}
	fontSizes    = map[string]float64{"xx-small": 9, "x-small": 10, "small": 13, "medium": 16,
		"large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48}
	monoNames = set("monospace", "ui-monospace", "courier", "courier new", "consolas", "menlo", "monaco",
		"sfmono-regular", "sf mono", "dejavu sans mono", "liberation mono", "go mono", "fira code",
		"fira mono", "source code pro", "jetbrains mono", "cascadia code", "lucida console", "andale mono")
	serifNames = set("serif", "ui-serif", "times", "times new roman", "georgia", "dejavu serif",
		"liberation serif", "cambria", "palatino", "garamond", "book antiqua")
)

// initial is every property's initial value.
func initial() Style {
	return Style{
		Display:    Inline,
		Color:      color.NRGBA{0, 0, 0, 255},
		FontSize:   16,
		FontWeight: 400,
		LineHeight: 16 * 1.2,
		lineNum:    -1,
		Width:      Length{Unit: Auto},
		Height:     Length{Unit: Auto},
		MaxWidth:   Length{Unit: None},
		// medium; computed to 0 while the style is none
		BorderWidth: [4]float64{3, 3, 3, 3},
	}
}

// computeStyle computes an element's style from its declared values
// (nil where nothing was declared) and its parent's computed style.
func computeStyle(decl *[numProps][]Token, parent *Style, root float64, m Media) Style {
	s := initial()
	if parent == nil {
		p := initial()
		parent = &p
	}
	var initialColor [4]bool // border colors left at their initial currentcolor
	for p := prop(0); p < numProps; p++ {
		v := decl[p]
		kw := ""
		if len(v) == 1 && v[0].Kind == Ident {
			kw = strings.ToLower(v[0].Value)
		}
		if kw == "revert" {
			kw = "unset"
		}
		switch {
		case kw == "inherit", kw == "unset" && inherited[p], v == nil && inherited[p]:
			s.inherit(p, parent)
		case kw == "initial", kw == "unset", v == nil:
			if p >= pBorderTopColor && p <= pBorderLeftColor {
				initialColor[p-pBorderTopColor] = true
			}
		default:
			if !s.apply(p, v, parent, root, m) {
				if inherited[p] {
					s.inherit(p, parent) // an invalid value acts as unset
				}
			}
		}
	}
	// Propagate decorations (CSS Text Decoration §2: drawn across
	// descendants), and finish values that depend on others.
	s.Decoration |= parent.Decoration
	for i := 0; i < 4; i++ {
		if s.BorderStyle[i] == BorderNone || s.BorderStyle[i] == BorderHidden {
			s.BorderWidth[i] = 0
		}
		if initialColor[i] {
			s.BorderColor[i] = s.Color
		}
	}
	switch {
	case s.lineNum < 0:
		s.LineHeight = 1.2 * s.FontSize
	case s.lineNum > 0:
		s.LineHeight = s.lineNum * s.FontSize
	}
	return s
}

func (s *Style) inherit(p prop, parent *Style) {
	switch p {
	case pColor:
		s.Color = parent.Color
	case pFontSize:
		s.FontSize = parent.FontSize
	case pFontWeight:
		s.FontWeight = parent.FontWeight
	case pFontStyle:
		s.Italic = parent.Italic
	case pFontFamily:
		s.Family = parent.Family
	case pLineHeight:
		s.LineHeight, s.lineNum = parent.LineHeight, parent.lineNum
	case pTextAlign:
		s.TextAlign = parent.TextAlign
	case pWhiteSpace:
		s.WhiteSpace = parent.WhiteSpace
	case pListStyle:
		s.ListStyle = parent.ListStyle
	case pTransform:
		s.Transform = parent.Transform
	case pVisibility:
		s.Hidden = parent.Hidden
	case pBorderCollapse:
		s.BorderCollapse = parent.BorderCollapse
	case pBorderSpacing:
		s.BorderSpacing = parent.BorderSpacing
	case pBackground:
		s.Background = parent.Background
	case pDisplay:
		s.Display = parent.Display
	case pDecoration:
		s.Decoration = parent.Decoration
	case pVerticalAlign:
		s.VerticalAlign = parent.VerticalAlign
	case pWidth:
		s.Width = parent.Width
	case pMinWidth:
		s.MinWidth = parent.MinWidth
	case pMaxWidth:
		s.MaxWidth = parent.MaxWidth
	case pHeight:
		s.Height = parent.Height
	default:
		switch {
		case p >= pMarginTop && p <= pMarginLeft:
			s.Margin[p-pMarginTop] = parent.Margin[p-pMarginTop]
		case p >= pPaddingTop && p <= pPaddingLeft:
			s.Padding[p-pPaddingTop] = parent.Padding[p-pPaddingTop]
		case p >= pBorderTopStyle && p <= pBorderLeftStyle:
			s.BorderStyle[p-pBorderTopStyle] = parent.BorderStyle[p-pBorderTopStyle]
		case p >= pBorderTopWidth && p <= pBorderLeftWidth:
			s.BorderWidth[p-pBorderTopWidth] = parent.BorderWidth[p-pBorderTopWidth]
		case p >= pBorderTopColor && p <= pBorderLeftColor:
			s.BorderColor[p-pBorderTopColor] = parent.BorderColor[p-pBorderTopColor]
		}
	}
}

// apply computes one declared value into s, reporting whether it was
// valid. Properties are applied in prop order, so color and font-size are
// already computed when later ones need them.
func (s *Style) apply(p prop, v []Token, parent *Style, root float64, m Media) bool {
	kw := ""
	if len(v) == 1 && v[0].Kind == Ident {
		kw = strings.ToLower(v[0].Value)
	}
	lc := lengthCtx{em: s.FontSize, rem: root, vw: m.Width, vh: m.Height}
	switch p {
	case pDisplay:
		d, ok := displays[kw]
		s.Display = d
		return ok
	case pColor:
		c, ok := parseColor(v, parent.Color)
		s.Color = c
		return ok
	case pBackground:
		c, ok := parseColor(v, s.Color)
		s.Background = c
		return ok
	case pFontSize:
		plc := lengthCtx{em: parent.FontSize, rem: root, vw: m.Width, vh: m.Height}
		switch {
		case fontSizes[kw] > 0:
			s.FontSize = fontSizes[kw]
		case kw == "smaller":
			s.FontSize = parent.FontSize / 1.2
		case kw == "larger":
			s.FontSize = parent.FontSize * 1.2
		case len(v) == 1 && v[0].Kind == Percentage && v[0].Num >= 0:
			s.FontSize = parent.FontSize * v[0].Num / 100
		default:
			f, ok := plc.length(singleTok(v))
			if !ok || len(v) != 1 || f < 0 {
				return false
			}
			s.FontSize = f
		}
		// Keep text inside what a glyph cache can hold.
		s.FontSize = math.Max(1, math.Min(512, s.FontSize))
		return s.FontSize > 0
	case pFontWeight:
		switch {
		case kw == "normal":
			s.FontWeight = 400
		case kw == "bold":
			s.FontWeight = 700
		case kw == "bolder":
			s.FontWeight = bolder(parent.FontWeight)
		case kw == "lighter":
			s.FontWeight = lighter(parent.FontWeight)
		case len(v) == 1 && v[0].Kind == Number && v[0].Num >= 1 && v[0].Num <= 1000:
			s.FontWeight = int(v[0].Num)
		default:
			return false
		}
		return true
	case pFontStyle:
		switch kw {
		case "normal":
			s.Italic = false
		case "italic", "oblique":
			s.Italic = true
		default:
			return false
		}
		return true
	case pFontFamily:
		s.Family = family(v)
		return true
	case pLineHeight:
		s.lineNum = 0
		switch {
		case kw == "normal":
			s.lineNum = -1
		case len(v) == 1 && v[0].Kind == Number && v[0].Num > 0:
			s.lineNum = math.Min(v[0].Num, 100)
		case len(v) == 1 && v[0].Kind == Number && v[0].Num == 0:
			s.LineHeight = 0
			s.LineHeight = s.lineNum * s.FontSize
		case len(v) == 1 && v[0].Kind == Percentage && v[0].Num >= 0:
			s.LineHeight = s.FontSize * math.Min(v[0].Num, 10000) / 100
		default:
			f, ok := lc.length(singleTok(v))
			if !ok || len(v) != 1 || f < 0 {
				return false
			}
			s.LineHeight = f
		}
		return true
	case pTextAlign:
		a, ok := map[string]Align{"left": AlignStart, "start": AlignStart, "right": AlignRight, "end": AlignRight,
			"center": AlignCenter, "justify": AlignJustify, "-webkit-center": AlignCenter}[kw]
		s.TextAlign = a
		return ok
	case pWhiteSpace:
		w, ok := map[string]WhiteSpace{"normal": WSNormal, "nowrap": WSNoWrap, "pre": WSPre,
			"pre-wrap": WSPreWrap, "pre-line": WSPreLine, "break-spaces": WSPreWrap}[kw]
		s.WhiteSpace = w
		return ok
	case pDecoration:
		var d Decoration
		for _, t := range v {
			if t.Kind == Whitespace {
				continue
			}
			if t.Kind != Ident {
				return false
			}
			switch strings.ToLower(t.Value) {
			case "underline":
				d |= Underline
			case "line-through":
				d |= LineThrough
			case "overline":
				d |= Overline
			case "none":
			default:
				return false
			}
		}
		s.Decoration = d
		return true
	case pListStyle:
		l, ok := listStyles[kw]
		s.ListStyle = l
		return ok
	case pVerticalAlign:
		a, ok := map[string]VAlign{"baseline": Baseline, "sub": Sub, "super": Super, "top": Top,
			"middle": Middle, "bottom": Bottom, "text-top": TextTop, "text-bottom": TextBottom}[kw]
		s.VerticalAlign = a
		return ok
	case pTransform:
		t, ok := map[string]Transform{"none": TransformNone, "uppercase": Uppercase,
			"lowercase": Lowercase, "capitalize": Capitalize}[kw]
		s.Transform = t
		return ok
	case pVisibility:
		switch kw {
		case "visible":
			s.Hidden = false
		case "hidden", "collapse":
			s.Hidden = true
		default:
			return false
		}
		return true
	case pWidth, pMinWidth, pMaxWidth, pHeight:
		l, ok := lc.lengthOrPercent(v, p != pMaxWidth, p == pMaxWidth)
		if !ok || l.V < 0 {
			return false
		}
		switch p {
		case pWidth:
			s.Width = l
		case pMinWidth:
			if l.Unit == Auto {
				l = Length{}
			}
			s.MinWidth = l
		case pMaxWidth:
			s.MaxWidth = l
		case pHeight:
			s.Height = l
		}
		return true
	case pBorderCollapse:
		switch kw {
		case "collapse":
			s.BorderCollapse = true
		case "separate":
			s.BorderCollapse = false
		default:
			return false
		}
		return true
	case pBorderSpacing:
		w := fields(v)
		if len(w) == 0 || len(w) > 2 {
			return false
		}
		f, ok := lc.length(singleTok(w[0])) // the horizontal value is used for both
		if !ok || f < 0 {
			return false
		}
		s.BorderSpacing = f
		return true
	}
	switch {
	case p >= pMarginTop && p <= pMarginLeft:
		l, ok := lc.lengthOrPercent(v, true, false)
		s.Margin[p-pMarginTop] = l
		return ok
	case p >= pPaddingTop && p <= pPaddingLeft:
		l, ok := lc.lengthOrPercent(v, false, false)
		if !ok || l.V < 0 {
			return false
		}
		s.Padding[p-pPaddingTop] = l
		return true
	case p >= pBorderTopStyle && p <= pBorderLeftStyle:
		b, ok := borderStyles[kw]
		s.BorderStyle[p-pBorderTopStyle] = b
		return ok
	case p >= pBorderTopWidth && p <= pBorderLeftWidth:
		i := p - pBorderTopWidth
		if w, ok := borderWidths[kw]; ok {
			s.BorderWidth[i] = w
			return true
		}
		f, ok := lc.length(singleTok(v))
		if !ok || len(v) != 1 || f < 0 {
			return false
		}
		s.BorderWidth[i] = f
		return true
	case p >= pBorderTopColor && p <= pBorderLeftColor:
		c, ok := parseColor(v, s.Color)
		s.BorderColor[p-pBorderTopColor] = c
		return ok
	}
	return false
}

func singleTok(v []Token) Token {
	if len(v) == 1 {
		return v[0]
	}
	return Token{Kind: EOF}
}

// bolder and lighter follow CSS Fonts 4's table.
func bolder(w int) int {
	switch {
	case w < 350:
		return 400
	case w < 550:
		return 700
	case w < 900:
		return 900
	}
	return w
}

func lighter(w int) int {
	switch {
	case w < 100:
		return w
	case w < 550:
		return 100
	case w < 750:
		return 400
	}
	return 700
}

// family picks the generic family for a font-family list: the first name
// glass can place wins.
func family(v []Token) Family {
	for _, part := range splitCommas(v) {
		var words []string
		for _, t := range part {
			if t.Kind == Ident || t.Kind == String {
				words = append(words, strings.ToLower(t.Value))
			}
		}
		name := strings.Join(words, " ")
		switch {
		case monoNames[name]:
			return Monospace
		case serifNames[name]:
			return Serif
		case name == "sans-serif" || name == "system-ui" || name == "ui-sans-serif" || name == "-apple-system":
			return SansSerif
		}
	}
	return SansSerif
}
