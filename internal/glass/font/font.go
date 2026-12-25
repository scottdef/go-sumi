// Package font reads TrueType fonts and rasterizes their glyphs for glass:
// the head, hhea, hmtx, maxp, cmap (formats 4 and 12), loca, glyf (with
// composites) and kern (format 0) tables, and an exact-area coverage
// rasterizer for quadratic outlines. It ignores hinting bytecode, so text
// is unhinted, as on macOS.
//
// Every offset in the file is checked before it is used, so a hostile font
// returns an error or an empty glyph, never a panic or an endless loop.
package font

import (
	"errors"
	"fmt"
	"sort"
)

// GlyphID indexes a font's glyphs; 0 is .notdef, drawn for missing runes.
type GlyphID uint16

// Font is a parsed TrueType font. It keeps the file's bytes and decodes
// glyphs from them on demand.
type Font struct {
	data string // a string, so embedded fonts are read in place

	unitsPerEm       int
	locLong          bool
	numGlyphs        int
	numHMetrics      int
	ascent, descent  int // descent is negative, as in hhea
	lineGap          int
	xMin, yMin       int
	xMax, yMax       int
	glyf, loca, hmtx string
	cmap4            *cmap4
	cmap12           []cmapGroup
	kern             []kernPair
	name             string
	weight           int // OS/2 usWeightClass
	italic           bool
}

var errFont = errors.New("font: malformed TrueType data")

func be16(b string, i int) (uint16, bool) {
	if i < 0 || i+2 > len(b) {
		return 0, false
	}
	return uint16(b[i])<<8 | uint16(b[i+1]), true
}

func be32(b string, i int) (uint32, bool) {
	if i < 0 || i+4 > len(b) {
		return 0, false
	}
	return uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3]), true
}

func u16(b string, i int) int { v, _ := be16(b, i); return int(v) }

func i16(b string, i int) int { v, _ := be16(b, i); return int(int16(v)) }

// MaxFontBytes bounds what Parse accepts.
const MaxFontBytes = 32 << 20

// Parse reads a TrueType font (sfnt version 0x00010000 or 'true') from a
// copy of data.
func Parse(data []byte) (*Font, error) { return ParseString(string(data)) }

// ParseString is Parse without the copy: the font reads data in place.
func ParseString(data string) (*Font, error) {
	if len(data) > MaxFontBytes {
		return nil, fmt.Errorf("font: %d bytes is too big", len(data))
	}
	v, ok := be32(data, 0)
	if !ok || v != 0x00010000 && v != 0x74727565 {
		return nil, fmt.Errorf("font: not a TrueType font (%w)", errFont)
	}
	n := u16(data, 4)
	tables := map[string]string{}
	for i := 0; i < n; i++ {
		rec := 12 + 16*i
		if rec+16 > len(data) {
			return nil, errFont
		}
		tag := string(data[rec : rec+4])
		off, _ := be32(data, rec+8)
		ln, _ := be32(data, rec+12)
		if uint64(off)+uint64(ln) > uint64(len(data)) {
			return nil, fmt.Errorf("font: table %q runs past the end (%w)", tag, errFont)
		}
		tables[tag] = data[off : off+ln]
	}
	f := &Font{data: data}
	for _, t := range []string{"head", "hhea", "maxp", "hmtx", "cmap", "loca", "glyf"} {
		if _, ok := tables[t]; !ok {
			return nil, fmt.Errorf("font: no %s table (%w)", t, errFont)
		}
	}
	head := tables["head"]
	if len(head) < 54 {
		return nil, errFont
	}
	f.unitsPerEm = u16(head, 18)
	if f.unitsPerEm < 16 || f.unitsPerEm > 16384 {
		return nil, fmt.Errorf("font: unitsPerEm %d (%w)", f.unitsPerEm, errFont)
	}
	f.xMin, f.yMin, f.xMax, f.yMax = i16(head, 36), i16(head, 38), i16(head, 40), i16(head, 42)
	f.locLong = i16(head, 50) == 1
	hhea := tables["hhea"]
	if len(hhea) < 36 {
		return nil, errFont
	}
	f.ascent, f.descent, f.lineGap = i16(hhea, 4), i16(hhea, 6), i16(hhea, 8)
	f.numHMetrics = u16(hhea, 34)
	f.numGlyphs = u16(tables["maxp"], 4)
	if f.numGlyphs == 0 || f.numHMetrics == 0 || f.numHMetrics > f.numGlyphs {
		return nil, errFont
	}
	f.hmtx, f.loca, f.glyf = tables["hmtx"], tables["loca"], tables["glyf"]
	if len(f.hmtx) < 4*f.numHMetrics {
		return nil, errFont
	}
	need := (f.numGlyphs + 1) * 2
	if f.locLong {
		need *= 2
	}
	if len(f.loca) < need {
		return nil, errFont
	}
	if err := f.parseCmap(tables["cmap"]); err != nil {
		return nil, err
	}
	f.parseKern(tables["kern"])
	if os2 := tables["OS/2"]; len(os2) >= 64 {
		f.weight = u16(os2, 4)
		f.italic = u16(os2, 62)&1 != 0
	}
	f.name = familyName(tables["name"])
	return f, nil
}

// UnitsPerEm is the font's design grid.
func (f *Font) UnitsPerEm() int { return f.unitsPerEm }

// NumGlyphs is how many glyphs the font has.
func (f *Font) NumGlyphs() int { return f.numGlyphs }

// Name is the font's family name from its name table, if it has one.
func (f *Font) Name() string { return f.name }

// VMetrics returns ascent, descent (negative) and line gap in font units.
func (f *Font) VMetrics() (ascent, descent, lineGap int) { return f.ascent, f.descent, f.lineGap }

// Advance is glyph g's advance width in font units.
func (f *Font) Advance(g GlyphID) int {
	i := int(g)
	if i >= f.numGlyphs {
		return 0
	}
	if i >= f.numHMetrics {
		i = f.numHMetrics - 1 // the last advance repeats (monospaced tails)
	}
	return u16(f.hmtx, 4*i)
}

type cmap4 struct {
	segs                       int
	end, start, delta, rangeOf string
	rangeBase                  int // offset of rangeOf within the subtable
	sub                        string
}

type cmapGroup struct{ start, end, glyph uint32 }

func (f *Font) parseCmap(b string) error {
	n := u16(b, 2)
	var best4, best12 string
	for i := 0; i < n; i++ {
		rec := 4 + 8*i
		pid, ok1 := be16(b, rec)
		eid, ok2 := be16(b, rec+2)
		off, ok3 := be32(b, rec+4)
		if !ok1 || !ok2 || !ok3 || int(off) >= len(b) {
			continue
		}
		sub := b[off:]
		unicode := pid == 0 || pid == 3 && (eid == 1 || eid == 10)
		if !unicode {
			continue
		}
		switch u16(sub, 0) {
		case 4:
			if best4 == "" {
				best4 = sub
			}
		case 12:
			best12 = sub
		}
	}
	if best12 != "" {
		ln, _ := be32(best12, 4)
		if int(ln) <= len(best12) {
			ng, _ := be32(best12, 12)
			if 16+uint64(ng)*12 <= uint64(ln) {
				for i := 0; i < int(ng); i++ {
					o := 16 + 12*i
					s, _ := be32(best12, o)
					e, _ := be32(best12, o+4)
					g, _ := be32(best12, o+8)
					if s <= e && e <= 0x10FFFF {
						f.cmap12 = append(f.cmap12, cmapGroup{s, e, g})
					}
				}
				sort.Slice(f.cmap12, func(i, j int) bool { return f.cmap12[i].start < f.cmap12[j].start })
			}
		}
	}
	if best4 != "" {
		ln := u16(best4, 2)
		if ln > len(best4) {
			ln = len(best4)
		}
		sub := best4[:ln]
		segs := u16(sub, 6) / 2
		if 16+8*segs <= len(sub) {
			c := &cmap4{segs: segs, sub: sub}
			c.end = sub[14 : 14+2*segs]
			c.start = sub[16+2*segs : 16+4*segs]
			c.delta = sub[16+4*segs : 16+6*segs]
			c.rangeBase = 16 + 6*segs
			c.rangeOf = sub[c.rangeBase : 16+8*segs]
			f.cmap4 = c
		}
	}
	if f.cmap4 == nil && f.cmap12 == nil {
		return fmt.Errorf("font: no Unicode cmap (%w)", errFont)
	}
	return nil
}

// Index returns r's glyph, or 0 (.notdef) if the font lacks it.
func (f *Font) Index(r rune) GlyphID {
	if r < 0 || r > 0x10FFFF {
		return 0
	}
	if f.cmap12 != nil {
		g := f.cmap12
		i := sort.Search(len(g), func(i int) bool { return g[i].end >= uint32(r) })
		if i < len(g) && g[i].start <= uint32(r) {
			id := g[i].glyph + uint32(r) - g[i].start
			if id < uint32(f.numGlyphs) {
				return GlyphID(id)
			}
		}
		return 0
	}
	c := f.cmap4
	if c == nil || r > 0xFFFF {
		return 0
	}
	// Binary search the segment whose end is ≥ r.
	lo, hi := 0, c.segs
	for lo < hi {
		m := (lo + hi) / 2
		if u16(c.end, 2*m) < int(r) {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= c.segs || u16(c.start, 2*lo) > int(r) {
		return 0
	}
	delta := u16(c.delta, 2*lo)
	ro := u16(c.rangeOf, 2*lo)
	var id int
	if ro == 0 {
		id = (int(r) + delta) & 0xFFFF
	} else {
		at := c.rangeBase + 2*lo + ro + 2*(int(r)-u16(c.start, 2*lo))
		v, ok := be16(c.sub, at)
		if !ok || v == 0 {
			return 0
		}
		id = (int(v) + delta) & 0xFFFF
	}
	if id >= f.numGlyphs {
		return 0
	}
	return GlyphID(id)
}

type kernPair struct {
	pair uint32 // left<<16 | right
	v    int16
}

// parseKern reads the first horizontal format 0 subtable of a version 0
// kern table; other kerning (GPOS) glass leaves alone.
func (f *Font) parseKern(b string) {
	if u16(b, 0) != 0 || u16(b, 2) == 0 {
		return
	}
	cov := u16(b, 8)
	if cov&1 == 0 || cov>>8 != 0 { // horizontal, format 0
		return
	}
	n := u16(b, 10)
	if 18+6*n > len(b) {
		n = (len(b) - 18) / 6
	}
	for i := 0; i < n; i++ {
		o := 18 + 6*i
		p, _ := be32(b, o)
		f.kern = append(f.kern, kernPair{p, int16(u16(b, o+4))})
	}
	sort.Slice(f.kern, func(i, j int) bool { return f.kern[i].pair < f.kern[j].pair })
}

// Kern is the kerning between a and b in font units.
func (f *Font) Kern(a, b GlyphID) int {
	if len(f.kern) == 0 {
		return 0
	}
	key := uint32(a)<<16 | uint32(b)
	i := sort.Search(len(f.kern), func(i int) bool { return f.kern[i].pair >= key })
	if i < len(f.kern) && f.kern[i].pair == key {
		return int(f.kern[i].v)
	}
	return 0
}

// familyName reads name ID 1 from a Windows Unicode or Mac Roman record.
func familyName(b string) string {
	n := u16(b, 2)
	strs := u16(b, 4)
	for i := 0; i < n && i < 256; i++ {
		rec := 6 + 12*i
		pid, eid, nid := u16(b, rec), u16(b, rec+2), u16(b, rec+6)
		ln, off := u16(b, rec+8), u16(b, rec+10)
		if nid != 1 || strs+off+ln > len(b) {
			continue
		}
		s := b[strs+off : strs+off+ln]
		switch {
		case pid == 3 && eid == 1 || pid == 0:
			r := make([]rune, 0, ln/2)
			for j := 0; j+1 < len(s); j += 2 {
				r = append(r, rune(u16(s, j)))
			}
			return string(r)
		case pid == 1 && eid == 0:
			return string(s)
		}
	}
	return ""
}
