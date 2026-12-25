package font

import (
	"container/list"
	"math"
	"sync"
)

// Face is a font at one size in px.
type Face struct {
	Font  *Font
	Size  float64
	scale float64
	cache *Cache
}

// Face returns f at size px, drawing glyphs through cache (nil for no
// caching).
func (f *Font) Face(size float64, cache *Cache) *Face {
	return &Face{Font: f, Size: size, scale: size / float64(f.unitsPerEm), cache: cache}
}

// Index maps r to its glyph in the face's font.
func (fc *Face) Index(r rune) GlyphID { return fc.Font.Index(r) }

// Ascent, Descent and LineGap are in px; Descent is positive, below the
// baseline.
func (fc *Face) Ascent() float64  { return float64(fc.Font.ascent) * fc.scale }
func (fc *Face) Descent() float64 { return -float64(fc.Font.descent) * fc.scale }
func (fc *Face) LineGap() float64 { return float64(fc.Font.lineGap) * fc.scale }

// Advance is r's advance width in px.
func (fc *Face) Advance(r rune) float64 { return float64(fc.Font.Advance(fc.Font.Index(r))) * fc.scale }

// GlyphAdvance is g's advance width in px.
func (fc *Face) GlyphAdvance(g GlyphID) float64 { return float64(fc.Font.Advance(g)) * fc.scale }

// Kern is the kerning between a and b in px.
func (fc *Face) Kern(a, b GlyphID) float64 { return float64(fc.Font.Kern(a, b)) * fc.scale }

// Subpixel is how many horizontal positions per pixel glyphs are cached
// at: enough that spacing at small sizes doesn't drift by whole pixels.
const Subpixel = 4

// Glyph returns g's mask with the pen at fractional x offset frac (0..1),
// rounded to 1/Subpixel.
func (fc *Face) Glyph(g GlyphID, frac float64) Mask {
	sub := int(math.Floor(frac*Subpixel+0.5)) % Subpixel
	if sub < 0 {
		sub += Subpixel
	}
	k := key{fc.Font, g, math.Float64bits(fc.Size), uint8(sub)}
	if fc.cache != nil {
		if m, ok := fc.cache.get(k); ok {
			return m
		}
	}
	o := fc.Font.LoadOutline(g)
	if fc.cache == nil {
		return Rasterize(o, fc.scale, float64(sub)/Subpixel, nil)
	}
	fc.cache.rmu.Lock() // the accumulation buffer is shared
	m := Rasterize(o, fc.scale, float64(sub)/Subpixel, &fc.cache.r)
	fc.cache.rmu.Unlock()
	fc.cache.put(k, m)
	return m
}

type key struct {
	f    *Font
	g    GlyphID
	size uint64
	sub  uint8
}

// Cache keeps rasterized glyphs, least recently used out first, within a
// byte budget.
type Cache struct {
	mu    sync.Mutex
	max   int
	bytes int
	lru   *list.List // of *item, most recent at the front
	m     map[key]*list.Element
	rmu   sync.Mutex // guards r, the accumulation buffer reused across glyphs
	r     rasterizer
}

type item struct {
	k key
	m Mask
}

// NewCache makes a cache that holds at most maxBytes of masks.
func NewCache(maxBytes int) *Cache {
	return &Cache{max: maxBytes, lru: list.New(), m: map[key]*list.Element{}}
}

// Bytes is how many mask bytes the cache holds.
func (c *Cache) Bytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

// Len is how many masks the cache holds.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

func (c *Cache) get(k key) (Mask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.lru.MoveToFront(e)
		return e.Value.(*item).m, true
	}
	return Mask{}, false
}

const itemOverhead = 96 // map entry, list element, item header

func (c *Cache) put(k key, m Mask) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; ok {
		return
	}
	cost := len(m.A) + itemOverhead
	if cost > c.max {
		return // bigger than the whole cache: drawn, never kept
	}
	for c.bytes+cost > c.max {
		old := c.lru.Back()
		it := old.Value.(*item)
		c.lru.Remove(old)
		delete(c.m, it.k)
		c.bytes -= len(it.m.A) + itemOverhead
	}
	c.m[k] = c.lru.PushFront(&item{k, m})
	c.bytes += cost
}
