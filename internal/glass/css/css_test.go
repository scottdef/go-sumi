package css

import (
	"image/color"
	"math"
	"os"
	"strings"
	"testing"

	"sumi/internal/glass/html"
	"sumi/internal/md"
)

func toks(s string) string {
	var b []string
	for _, t := range Tokenize(s) {
		if t.Kind == EOF {
			break
		}
		b = append(b, t.String())
	}
	return strings.Join(b, "|")
}

func TestTokenize(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a{color:red}", "a|{|color|:|red|}"},
		{"#x .y [z=\"q\"]", `#x| |.|y| |[|z|=|"q"|]`},
		{"12px 1.5em -3 +.5 50% 1e3", "12px| |1.5em| |-3| |0.5| |50%| |1000"},
		{"/* c */ a /* d", " |a| "},
		{"url(x.png) url( 'y' ) url(a b)", `url(x.png)| |url(| |"y"| |)| |<bad-url>`},
		{"rgb(1, 2,3)", "rgb(|1|,| |2|,|3|)"},
		{"@media screen", "@media| |screen"},
		{`"a\"b" 'c`, `"a\"b"| |"c"`},
		{"\"a\nb\"", "<bad-string>| |b|\"\""},
		{`\41 b -foo --x -1px`, "Ab| |-foo| |--x| |-1px"},
		{"<!-- a -->", "<!--| |a| |-->"},
		{"!important;", "!|important|;"},
		{"a\x00b \xff", "a\uFFFDb| |\uFFFD"},
	} {
		if got := toks(c.in); got != c.want {
			t.Errorf("Tokenize(%q)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	if h := Tokenize("#1a")[0]; h.Kind != Hash || h.ID {
		t.Errorf("#1a: %+v, want a hash that is not an id", h)
	}
	if n := Tokenize("1e999")[0]; n.Num != 1e308 {
		t.Errorf("1e999 = %v", n.Num)
	}
}

func sel(t *testing.T, s string) Selector {
	t.Helper()
	tk := Tokenize(s)
	ss, ok := parseSelectors(trimWS(tk[:len(tk)-1]))
	if !ok || len(ss) != 1 {
		t.Fatalf("selector %q did not parse", s)
	}
	return ss[0]
}

func TestSpecificity(t *testing.T) {
	for _, c := range []struct {
		s    string
		want uint32
	}{
		{"*", 0},
		{"li", 1},
		{"ul li", 2},
		{"ul ol+li", 3},
		{"h1 + *[rel=up]", 0x0101},
		{"ul ol li.red", 0x0103},
		{"li.red.level", 0x0201},
		{"#x34y", 0x010000},
		{"#s12:not(FOO)", 0x010001},
		{".foo :is(.bar, #baz)", 0x010100},
		{":where(#a, .b) p", 1},
		{"a:hover", 0x0101},
		{"p::before", 2},
		{"tr:nth-child(2n+1)", 0x0101},
	} {
		if got := sel(t, c.s).Specificity; got != c.want {
			t.Errorf("%q: specificity %#x, want %#x", c.s, got, c.want)
		}
	}
	for _, bad := range []string{"", "a >", "> a", "a..b", "[", "[a=]", ":nth-child(x)", ":not(", "a b,", "a ! b"} {
		tk := Tokenize(bad)
		if _, ok := parseSelectors(trimWS(tk[:len(tk)-1])); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

const matchDoc = `<div id=top class="a b"><ul><li class=one>1</li><li lang=en-US data-x="foo bar">2</li><li><a href=x>3</a></li></ul>
<p>p1</p><p class=b>p2</p><span></span><input type=checkbox checked disabled></div>`

func TestMatch(t *testing.T) {
	doc, _ := html.Parse(strings.NewReader(matchDoc))
	var els []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.Element {
			els = append(els, n)
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			walk(c)
		}
	}
	walk(doc)
	names := func(s Selector) string {
		var out []string
		for _, e := range els {
			if s.Match(e) {
				name := e.Tag
				if v, ok := e.Get("class"); ok {
					name += "." + strings.ReplaceAll(v, " ", ".")
				}
				out = append(out, name)
			}
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct{ s, want string }{
		{"li", "li.one li li"},
		{".b", "div.a.b p.b"},
		{".a.b", "div.a.b"},
		{"#top > ul > li:first-child", "li.one"},
		{"li:last-child a:link", "a"},
		{"li + li", "li li"},
		{"li.one ~ li", "li li"},
		{"[lang|=en]", "li"},
		{"[data-x~=bar]", "li"},
		{"[data-x^=fo][data-x$=ar][data-x*=o]", "li"},
		{"[DATA-X=FOO i]", ""},
		{"[data-x='FOO BAR' i]", "li"},
		{"li:nth-child(odd)", "li.one li"},
		{"li:nth-child(2)", "li"},
		{"li:nth-last-child(1)", "li"},
		{"p:nth-of-type(2)", "p.b"},
		{"p:first-of-type", "p"},
		{"span:empty", "span"},
		{"html:root", "html"},
		{"div :not(li, ul)", "a p p.b span input"},
		{"input:checked:disabled", "input"},
		{"a:hover", ""},
		{"p::before", ""},
		{":unknown-thing", ""},
		{"ul > li > a, x", "a"},
	} {
		tk := Tokenize(c.s)
		ss, ok := parseSelectors(trimWS(tk[:len(tk)-1]))
		if !ok {
			t.Errorf("%q did not parse", c.s)
			continue
		}
		var got []string
		for _, s := range ss {
			if n := names(s); n != "" {
				got = append(got, n)
			}
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%q matches %q, want %q", c.s, g, c.want)
		}
	}
}

// styleOf computes the style of the element with id x in body.
func styleOf(t *testing.T, sheet, body string) *Style {
	t.Helper()
	return styleEnv(t, sheet, body, Env{Media: Media{Width: 1024, Height: 768}})
}

func styleEnv(t *testing.T, sheet, body string, env Env) *Style {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	st := Compute(doc, append([]*Sheet{ParseSheet(sheet)}, DocumentSheets(doc, nil)...), env)
	var find func(*html.Node) *html.Node
	find = func(n *html.Node) *html.Node {
		if v, _ := n.Get("id"); v == "x" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			if f := find(c); f != nil {
				return f
			}
		}
		return nil
	}
	x := find(doc)
	if x == nil {
		t.Fatalf("no #x in %q", body)
	}
	return st.Of(x)
}

var (
	red   = color.NRGBA{255, 0, 0, 255}
	green = color.NRGBA{0, 128, 0, 255}
	blue  = color.NRGBA{0, 0, 255, 255}
	black = color.NRGBA{0, 0, 0, 255}
)

func TestCascadeOrder(t *testing.T) {
	for _, c := range []struct {
		name, sheet, body string
		want              color.NRGBA
	}{
		{"later wins", "p{color:red} p{color:green}", "<p id=x>", green},
		{"specificity beats order", ".c{color:green} p{color:red}", "<p id=x class=c>", green},
		{"id beats classes", "#x{color:green} .a.b.c{color:red}", "<p id=x class='a b c'>", green},
		{"important beats specificity", "p{color:green!important} #x{color:red}", "<p id=x>", green},
		{"inline beats id", "#x{color:red}", "<p id=x style='color:green'>", green},
		{"important beats inline", "p{color:green !important}", "<p id=x style='color:red'>", green},
		{"inline important wins", "p{color:red !important}", "<p id=x style='color:green !important'>", green},
		{"author beats UA", "a{color:green}", "<a id=x href=y>", green},
		{"UA applies", "", "<a id=x href=y>", color.NRGBA{0, 0, 0xee, 255}},
		{"invalid value ignored", "p{color:green} p{color:nonsense}", "<p id=x>", green},
		{"bad selector drops rule", "p{color:green} p, a:::b {color:red}", "<p id=x>", green},
		{"style element", "", "<style>p{color:green}</style><p id=x>", green},
		{"hint below author", "font{color:green}", "<font id=x color=red>", green},
		{"hint above UA", "", "<font id=x color=green>", green},
		{"media print skipped", "p{color:green} @media print{p{color:red}}", "<p id=x>", green},
		{"media width", "@media (min-width: 800px){p{color:green}} @media (max-width:799px){p{color:red}}", "<p id=x>", green},
		{"style media attr", "p{color:green}", "<style media=print>p{color:red}</style><p id=x>", green},
		{"nested at-rules skipped", "@font-face{font-family:x} @keyframes k{from{color:red}} p{color:green}", "<p id=x>", green},
		{"comments and CDO", "<!-- p{color:green} -->", "<p id=x>", green},
		{"inherit keyword", "div{color:green} p{color:red} #x{color:inherit}", "<div><p id=x>", green},
		{"currentcolor", "div{color:green} p{color:currentcolor}", "<div><p id=x>", green},
		{"unset inherits", "div{color:green} p{color:red} #x{color:unset}", "<div><p id=x>", green},
		{"initial", "div{color:red} #x{color:initial}", "<div><p id=x>", black},
	} {
		if got := styleOf(t, c.sheet, c.body).Color; got != c.want {
			t.Errorf("%s: color %v, want %v", c.name, got, c.want)
		}
	}
	dark := styleEnv(t, "p{color:red} @media (prefers-color-scheme: dark){p{color:green}}", "<p id=x>", Env{Media: Media{Width: 1, Dark: true}})
	if dark.Color != green {
		t.Errorf("dark media: %v", dark.Color)
	}
}

func TestColors(t *testing.T) {
	if n := NamedColors(); n != 149 {
		t.Errorf("%d named colors, want 148 and transparent", n)
	}
	for _, c := range []struct {
		v    string
		want color.NRGBA
	}{
		{"red", red}, {"RebeccaPurple", color.NRGBA{0x66, 0x33, 0x99, 255}},
		{"#f00", red}, {"#ff000080", color.NRGBA{255, 0, 0, 128}}, {"#f008", color.NRGBA{255, 0, 0, 0x88}},
		{"rgb(0, 128, 0)", green}, {"rgb(0 0 255)", blue}, {"rgba(255,0,0,.5)", color.NRGBA{255, 0, 0, 128}},
		{"rgb(100%, 0%, 0% / 50%)", color.NRGBA{255, 0, 0, 128}},
		{"hsl(120, 100%, 25.1%)", green}, {"hsl(0deg 100% 50%)", red}, {"hsla(240,100%,50%,1)", blue},
		{"transparent", color.NRGBA{}},
	} {
		if got := styleOf(t, "#x{color:"+c.v+"}", "<p id=x>").Color; got != c.want {
			t.Errorf("%s = %v, want %v", c.v, got, c.want)
		}
	}
	for _, bad := range []string{"#ff", "#ggg", "rgb(1,2)", "reddish", "rgb(a,b,c)", "hsl(1,2,3)"} {
		if got := styleOf(t, "#x{color:green;color:"+bad+"}", "<p id=x>").Color; got != green {
			t.Errorf("%s accepted as %v", bad, got)
		}
	}
}

func TestProperties(t *testing.T) {
	type check func(*Style) bool
	for _, c := range []struct {
		decl string
		ok   check
	}{
		{"display:block", func(s *Style) bool { return s.Display == Block }},
		{"display:flex", func(s *Style) bool { return s.Display == Block }},
		{"display:none", func(s *Style) bool { return s.Display == DisplayNone }},
		{"display:wobble", func(s *Style) bool { return s.Display == Block }}, // UA p stays
		{"background-color:red", func(s *Style) bool { return s.Background == red }},
		{"background:url(x.png) red no-repeat", func(s *Style) bool { return s.Background == red }},
		{"font-size:20px", func(s *Style) bool { return s.FontSize == 20 }},
		{"font-size:2em", func(s *Style) bool { return s.FontSize == 32 }},
		{"font-size:150%", func(s *Style) bool { return s.FontSize == 24 }},
		{"font-size:large", func(s *Style) bool { return s.FontSize == 18 }},
		{"font-size:12pt", func(s *Style) bool { return s.FontSize == 16 }},
		{"font-size:larger", func(s *Style) bool { return math.Abs(s.FontSize-19.2) < 1e-9 }},
		{"font-size:-1px", func(s *Style) bool { return s.FontSize == 16 }},
		{"font-size:9999px", func(s *Style) bool { return s.FontSize == 512 }},
		{"font-weight:bold", func(s *Style) bool { return s.FontWeight == 700 }},
		{"font-weight:300", func(s *Style) bool { return s.FontWeight == 300 }},
		{"font-weight:bolder", func(s *Style) bool { return s.FontWeight == 700 }},
		{"font-style:italic", func(s *Style) bool { return s.Italic }},
		{"font-family:'Fira Code', monospace", func(s *Style) bool { return s.Family == Monospace }},
		{"font-family:Georgia, serif", func(s *Style) bool { return s.Family == Serif }},
		{"font-family:Comic Sans MS", func(s *Style) bool { return s.Family == SansSerif }},
		{"line-height:1.5", func(s *Style) bool { return s.LineHeight == 24 }},
		{"line-height:30px", func(s *Style) bool { return s.LineHeight == 30 }},
		{"line-height:200%", func(s *Style) bool { return s.LineHeight == 32 }},
		{"line-height:normal", func(s *Style) bool { return s.LineHeight == 16*1.2 }},
		{"text-align:center", func(s *Style) bool { return s.TextAlign == AlignCenter }},
		{"white-space:pre-wrap", func(s *Style) bool { return s.WhiteSpace == WSPreWrap }},
		{"text-decoration:underline line-through", func(s *Style) bool { return s.Decoration == Underline|LineThrough }},
		{"text-decoration: red wavy underline", func(s *Style) bool { return s.Decoration == Underline }},
		{"list-style-type:upper-roman", func(s *Style) bool { return s.ListStyle == UpperRoman }},
		{"list-style:inside square", func(s *Style) bool { return s.ListStyle == Square }},
		{"vertical-align:super", func(s *Style) bool { return s.VerticalAlign == Super }},
		{"text-transform:uppercase", func(s *Style) bool { return s.Transform == Uppercase }},
		{"visibility:hidden", func(s *Style) bool { return s.Hidden }},
		{"margin:1px 2px 3px 4px", func(s *Style) bool {
			return s.Margin == [4]Length{px(1), px(2), px(3), px(4)}
		}},
		{"margin:1px 2px", func(s *Style) bool { return s.Margin == [4]Length{px(1), px(2), px(1), px(2)} }},
		{"margin:1px 2px 3px", func(s *Style) bool { return s.Margin == [4]Length{px(1), px(2), px(3), px(2)} }},
		{"margin:0 auto", func(s *Style) bool { return s.Margin[1].Unit == Auto && s.Margin[0] == px(0) }},
		{"margin:5%", func(s *Style) bool { return s.Margin[0] == Length{5, Percent} }},
		{"margin-left:-1em", func(s *Style) bool { return s.Margin[3] == px(-16) }},
		{"margin-inline: 3px 4px", func(s *Style) bool { return s.Margin[3] == px(3) && s.Margin[1] == px(4) }},
		{"padding:2em", func(s *Style) bool { return s.Padding[2] == px(32) }},
		{"padding:-1px", func(s *Style) bool { return s.Padding[0] == px(0) }},
		{"border:2px solid red", func(s *Style) bool {
			return s.BorderWidth == [4]float64{2, 2, 2, 2} && s.BorderStyle[3] == BorderSolid && s.BorderColor[1] == red
		}},
		{"border:solid", func(s *Style) bool { return s.BorderWidth[0] == 3 && s.BorderColor[0] == black }},
		{"border:2px red", func(s *Style) bool { return s.BorderWidth[0] == 0 }}, // no style, no border
		{"border-bottom:thin dotted blue", func(s *Style) bool {
			return s.BorderWidth == [4]float64{0, 0, 1, 0} && s.BorderStyle[2] == BorderDotted && s.BorderColor[2] == blue
		}},
		{"border-style:solid; border-width:1px 2px", func(s *Style) bool { return s.BorderWidth == [4]float64{1, 2, 1, 2} }},
		{"border-style:solid; border-color:red green", func(s *Style) bool { return s.BorderColor[1] == green }},
		{"width:50%", func(s *Style) bool { return s.Width == Length{50, Percent} }},
		{"width:10em", func(s *Style) bool { return s.Width == px(160) }},
		{"width:-5px", func(s *Style) bool { return s.Width.Unit == Auto }},
		{"max-width:40rem", func(s *Style) bool { return s.MaxWidth == px(640) }},
		{"max-width:none", func(s *Style) bool { return s.MaxWidth.Unit == None }},
		{"min-width:10vw", func(s *Style) bool { return s.MinWidth == px(102.4) }},
		{"height:auto", func(s *Style) bool { return s.Height.Unit == Auto }},
		{"border-collapse:collapse", func(s *Style) bool { return s.BorderCollapse }},
		{"border-spacing:4px 2px", func(s *Style) bool { return s.BorderSpacing == 4 }},
		{"font: italic bold 12px/30px Georgia, serif", func(s *Style) bool {
			return s.Italic && s.FontWeight == 700 && s.FontSize == 12 && s.LineHeight == 30 && s.Family == Serif
		}},
		{"font: 20px monospace", func(s *Style) bool { return s.FontSize == 20 && s.Family == Monospace && !s.Italic }},
		{"font: 10px / 2 sans-serif", func(s *Style) bool { return s.FontSize == 10 && s.LineHeight == 20 }},
		{"font: bold", func(s *Style) bool { return s.FontWeight == 400 }}, // invalid: no size or family
		{"margin: inherit", func(s *Style) bool { return s.Margin == [4]Length{px(7), px(7), px(7), px(7)} }},
		{"COLOR: red", func(s *Style) bool { return s.Color == red }},
		{"--custom: red; color: var(--custom)", func(s *Style) bool { return s.Color == black }},
	} {
		s := styleOf(t, "div{margin:7px} #x{"+c.decl+"}", "<div><p id=x>")
		if !c.ok(s) {
			t.Errorf("%s: got %+v", c.decl, *s)
		}
	}
}

func TestInheritance(t *testing.T) {
	s := styleOf(t, "div{font-size:20px; line-height:1.5; color:red; text-decoration:underline; margin:9px} span{font-size:10px}",
		"<div><span id=x>t</span></div>")
	if s.FontSize != 10 || s.LineHeight != 15 || s.Color != red || s.Decoration != Underline || s.Margin[0] != px(0) {
		t.Errorf("number line-height should inherit as a factor, decorations propagate, margins not: %+v", *s)
	}
	s = styleOf(t, "div{font-size:20px; line-height:150%} span{font-size:10px}", "<div><span id=x>t</span></div>")
	if s.LineHeight != 30 {
		t.Errorf("a percentage line-height inherits as px: %v", s.LineHeight)
	}
	s = styleOf(t, "div{font-size:20px} span{font-size:10px}", "<div><span id=x>t</span></div>")
	if s.LineHeight != 12 {
		t.Errorf("normal line-height follows the font size: %v", s.LineHeight)
	}
	s = styleOf(t, "html{font-size:10px} div{font-size:3em} #x{width:2rem; padding:1em}", "<div><p id=x>")
	if s.Width != px(20) || s.Padding[0] != px(30) {
		t.Errorf("rem and em: %+v", *s)
	}
}

func TestUA(t *testing.T) {
	src := "# T\n\n- a\n  - b\n\n| x | y |\n|:-:|--:|\n| 1 | 2 |\n\n`c` **s** *e* ~~d~~ [l](u)\n\n```\npre\n```\n"
	doc, err := html.Parse(strings.NewReader(md.String(src, md.Options{})))
	if err != nil {
		t.Fatal(err)
	}
	st := Compute(doc, nil, Env{Media: Media{Width: 800, Height: 600}})
	get := func(tag string, nth int) *Style {
		var found []*html.Node
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Is(tag) {
				found = append(found, n)
			}
			for c := n.FirstChild; c != nil; c = c.Next {
				walk(c)
			}
		}
		walk(doc)
		if nth >= len(found) {
			t.Fatalf("no %s #%d", tag, nth)
		}
		return st.Of(found[nth])
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"body margin", get("body", 0).Margin[0] == px(8)},
		{"h1", get("h1", 0).FontSize == 32 && get("h1", 0).FontWeight == 700 && get("h1", 0).Display == Block},
		{"ul", get("ul", 0).Padding[3] == px(40) && get("ul", 0).ListStyle == Disc},
		{"nested ul", get("ul", 1).ListStyle == Circle && get("ul", 1).Margin[0] == px(0)},
		{"li", get("li", 0).Display == ListItem},
		{"table", get("table", 0).Display == Table && get("table", 0).BorderSpacing == 2},
		{"th align", get("th", 0).TextAlign == AlignCenter && get("th", 1).TextAlign == AlignRight},
		{"td align", get("td", 1).TextAlign == AlignRight},
		{"code", get("code", 0).Family == Monospace},
		{"strong", get("strong", 0).FontWeight == 700},
		{"em", get("em", 0).Italic},
		{"del", get("del", 0).Decoration == LineThrough},
		{"a", get("a", 0).Decoration == Underline && get("a", 0).Color == color.NRGBA{0, 0, 0xee, 255}},
		{"pre", get("pre", 0).WhiteSpace == WSPre && get("pre", 0).Family == Monospace},
		{"code in pre", get("code", 1).WhiteSpace == WSPre},
		{"head hidden", get("head", 0).Display == DisplayNone},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("UA: %s", c.name)
		}
	}
}

func TestDocumentSheets(t *testing.T) {
	doc, _ := html.Parse(strings.NewReader(`<link rel=stylesheet href=a.css><style>p{color:red}</style><link rel="alternate stylesheet" href=b.css><link rel=stylesheet href=c.css media=print><link rel=icon href=d><p id=x>`))
	var asked []string
	sheets := DocumentSheets(doc, func(href string) (string, bool) {
		asked = append(asked, href)
		return "p{color:green}", href != "missing"
	})
	if strings.Join(asked, ",") != "a.css,c.css" || len(sheets) != 3 {
		t.Fatalf("asked %v, got %d sheets", asked, len(sheets))
	}
	st := Compute(doc, sheets, Env{Media: Media{Width: 800}})
	if c := st.Of(doc.Find("p")).Color; c != red {
		t.Errorf("tree order: the <style> after a.css wins, and print is skipped; got %v", c)
	}
}

func TestLimits(t *testing.T) {
	big := strings.Repeat("p{color:red}", MaxRules+100)
	if n := len(ParseSheet(big).Rules); n != MaxRules {
		t.Errorf("%d rules, want the cap %d", n, MaxRules)
	}
	deep := strings.Repeat(":not(", 50) + "p" + strings.Repeat(")", 50) + "{color:red}"
	if n := len(ParseSheet(deep).Rules); n != 0 {
		t.Errorf("nesting past maxNest kept %d rules", n)
	}
}

func FuzzCSS(f *testing.F) {
	for _, s := range []string{"p{color:red}", "@media (min-width:1px){a{margin:1px 2px}}", "#x:not(.a,.b)>p+q~r{font:italic 1em/2 serif}",
		"a{b:c;d", "url(", "\\", "/*", "}{", "@media{", "p{border:1e999px solid rgba(1,2,3,4)}"} {
		f.Add(s, "color:red")
	}
	doc, _ := html.Parse(strings.NewReader(`<div id=x class="a b"><p style="margin:1px">t<span>u</span></p><table><td>c</table></div>`))
	f.Fuzz(func(t *testing.T, sheet, inline string) {
		sh := ParseSheet(sheet)
		ParseInline(inline)
		st := Compute(doc, []*Sheet{sh}, Env{Media: Media{Width: 800, Height: 600}})
		for _, s := range st.m {
			bad := func(f float64) bool { return math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > maxLen*100 }
			if s.FontSize < 1 || s.FontSize > 512 || bad(s.LineHeight) || s.LineHeight < 0 {
				t.Fatalf("font %v line %v", s.FontSize, s.LineHeight)
			}
			for i := 0; i < 4; i++ {
				if bad(s.Margin[i].V) || bad(s.Padding[i].V) || s.Padding[i].V < 0 || bad(s.BorderWidth[i]) || s.BorderWidth[i] < 0 {
					t.Fatalf("box %+v", *s)
				}
			}
		}
	})
}

func BenchmarkCascadeTasksDoc(b *testing.B) {
	src, err := os.ReadFile("../../../docs/TASKS.md")
	if err != nil {
		b.Fatal(err)
	}
	doc, _ := html.Parse(strings.NewReader(md.String(string(src), md.Options{})))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st := Compute(doc, nil, Env{Media: Media{Width: 1920, Height: 1080}})
		if i == 0 {
			b.ReportMetric(float64(len(st.m)), "elements")
		}
	}
}
