package layout

import (
	"sumi/internal/glass/css"
	"sumi/internal/glass/font"
)

// goFonts picks from the Go fonts: monospace for monospace, sans for
// everything else, bold from weight 600.
type goFonts struct {
	set   *font.Set
	cache *font.Cache
}

// GoFonts returns Fonts that draw through cache.
func GoFonts(set *font.Set, cache *font.Cache) Fonts { return goFonts{set, cache} }

func (g goFonts) Face(st *css.Style) Face {
	f := g.set.Pick(st.Family == css.Monospace, font.Style{Bold: st.FontWeight >= 600, Italic: st.Italic})
	return f.Face(st.FontSize, g.cache)
}
