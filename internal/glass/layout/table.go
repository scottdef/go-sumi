package layout

import (
	"math"

	"sumi/internal/glass/css"
)

// MaxColumns caps a table's grid, so a colspan bomb can't allocate much.
const MaxColumns = 1000

type columns struct {
	n        int
	min, max []float64
	spacing  float64
}

// border is the table's border-box width when its columns take inner.
func (c columns) border(t *box, inner float64) float64 {
	border, pad := boxEdges(t.st, 0)
	return inner + c.spacing*float64(c.n+1) + border.l + border.r + pad.l + pad.r
}

func spacingOf(st *css.Style) float64 {
	if st.BorderCollapse {
		return 0
	}
	return math.Max(0, st.BorderSpacing)
}

// columns measures the table's columns from its cells' intrinsic widths
// (CSS 2.1 §17.5.2.2, the automatic layout): single-column cells first,
// then each spanning cell spreads what it lacks evenly over its columns.
func (l *layouter) columns(t *box) columns {
	c := columns{spacing: spacingOf(t.st)}
	for _, r := range t.kids {
		if r.kind != bRow {
			continue
		}
		n := 0
		for _, cell := range r.kids {
			n += cell.colsp
		}
		c.n = max(c.n, min(n, MaxColumns))
	}
	c.min, c.max = make([]float64, c.n), make([]float64, c.n)
	for pass := 0; pass < 2; pass++ {
		for _, r := range t.kids {
			if r.kind != bRow {
				continue
			}
			col := 0
			for _, cell := range r.kids {
				if col >= c.n {
					break
				}
				span := min(cell.colsp, c.n-col)
				if (span == 1) != (pass == 0) {
					col += span
					continue
				}
				mn, mx := l.intrinsic(cell)
				if span == 1 {
					c.min[col] = math.Max(c.min[col], mn)
					c.max[col] = math.Max(c.max[col], mx)
				} else {
					gap := c.spacing * float64(span-1)
					spread(c.min[col:col+span], mn-gap)
					spread(c.max[col:col+span], mx-gap)
				}
				col += span
			}
		}
	}
	for i := range c.max {
		c.max[i] = math.Max(c.max[i], c.min[i])
	}
	return c
}

// spread grows cols evenly until they total at least want.
func spread(cols []float64, want float64) {
	if lack := want - sum(cols); lack > 0 {
		for i := range cols {
			cols[i] += lack / float64(len(cols))
		}
	}
}

// widths gives each column its width when the columns together take inner.
func (c columns) widths(inner float64) []float64 {
	w := make([]float64, c.n)
	mn, mx := sum(c.min), sum(c.max)
	switch {
	case inner <= mn:
		copy(w, c.min)
	case inner <= mx:
		f := (inner - mn) / (mx - mn)
		for i := range w {
			w[i] = c.min[i] + (c.max[i]-c.min[i])*f
		}
	default:
		extra := inner - mx
		for i := range w {
			if mx > 0 {
				w[i] = c.max[i] + extra*c.max[i]/mx
			} else {
				w[i] = inner / float64(c.n)
			}
		}
	}
	return w
}

// table lays out a table in flow; tables are block formatting contexts,
// so their margins never collapse with their content.
func (l *layouter) table(t *box, cx, cw, y float64, m margins) (float64, margins) {
	st := t.st
	t.items = t.items[:0]
	t.through, t.baseline = false, -1
	c := l.columns(t)
	border, pad := boxEdges(st, cw)
	fixed := c.border(t, 0)
	autoL, autoR := st.Margin[3].Unit == css.Auto, st.Margin[1].Unit == css.Auto
	ml, mr := st.Margin[3].Resolve(cw, 0), st.Margin[1].Resolve(cw, 0)
	mn, mx := sum(c.min), sum(c.max)
	var inner float64
	if st.Width.Unit != css.Auto {
		// A table's width is its border box, in practice and in HTML.
		inner = math.Max(mn, st.Width.Resolve(cw, 0)-fixed)
	} else {
		inner = math.Max(mn, math.Min(mx, cw-ml-mr-fixed))
	}
	t.w = inner + fixed
	free := math.Max(0, cw-ml-mr-t.w)
	switch {
	case autoL && autoR:
		ml += free / 2
	case autoL:
		ml += free
	}
	t.x = cx + ml
	mt, mb := vmargins(t)
	cy := y + m.with(mt).sum()

	// Captions go above the grid, as wide as the table.
	for _, k := range t.kids {
		if k.kind == bCaption {
			k.bfc = true
			cy, _ = l.block(k, t.x, t.w, cy, margins{})
		}
	}
	t.y = cy
	widths := c.widths(inner)
	cy += border.t + pad.t + c.spacing
	for _, r := range t.kids {
		if r.kind != bRow {
			continue
		}
		r.x, r.y, r.w = t.x+border.l+pad.l+c.spacing, cy, inner+c.spacing*float64(max(c.n-1, 0))
		r.items, r.baseline = r.items[:0], -1
		x, col, rowH := r.x, 0, 0.0
		for _, cell := range r.kids {
			if col >= c.n {
				cell.w, cell.h = 0, 0
				continue
			}
			span := min(cell.colsp, c.n-col)
			w := sum(widths[col:col+span]) + c.spacing*float64(span-1)
			cb, cp := boxEdges(cell.st, w)
			cell.bfc, cell.fixed = true, true
			cell.fixedW = math.Max(0, w-cb.l-cb.r-cp.l-cp.r)
			l.block(cell, x, w, cy, margins{})
			cell.fixed = false
			rowH = math.Max(rowH, cell.h)
			x += w + c.spacing
			col += span
		}
		if r.st.Height.Unit == css.Px {
			rowH = math.Max(rowH, r.st.Height.V)
		}
		for _, cell := range r.kids {
			if cell.w == 0 && cell.h == 0 {
				continue
			}
			dy := 0.0
			switch cell.st.VerticalAlign {
			case css.Middle:
				dy = (rowH - cell.h) / 2
			case css.Bottom:
				dy = rowH - cell.h
			}
			if dy > 0 {
				shiftItems(cell.items, 0, dy)
				for _, k := range cell.kids {
					translate(k, 0, dy)
				}
				if cell.baseline >= 0 {
					cell.baseline += dy
				}
			}
			cell.h = rowH
			if r.baseline < 0 && cell.baseline >= 0 {
				r.baseline = cell.baseline
			}
		}
		if t.baseline < 0 {
			t.baseline = r.baseline
		}
		r.h = rowH
		cy += rowH + c.spacing
	}
	cy += pad.b + border.b
	t.h = cy - t.y
	if st.Height.Unit == css.Px && st.Height.V > t.h {
		t.h = st.Height.V
	}
	return t.y + t.h, margins{}.with(mb)
}
