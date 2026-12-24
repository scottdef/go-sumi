package md

import "strings"

// GFM tables: a paragraph's last line becomes the header row when the next
// line is a delimiter row with the same number of cells.

func tableStart(p *parser, c *node) int {
	if p.indented || c.kind != kPara || c != p.tip {
		return 0
	}
	rest := p.line[p.nextNonspace:]
	if strings.IndexByte(rest, '|') < 0 {
		return 0 // a bare "---" is a setext underline, not a one-column table
	}
	align, ok := delimRow(rest)
	if !ok {
		return 0
	}
	content := strings.TrimSuffix(string(c.content), "\n")
	i := strings.LastIndexByte(content, '\n')
	header := splitRow(content[i+1:])
	if len(header) != len(align) {
		return 0
	}
	p.closeUnmatchedBlocks()
	t := newNode(kTable)
	t.open, t.line, t.align, t.rows = true, p.lineNo-1, align, [][]string{header}
	c.insertAfter(t)
	if i < 0 {
		c.unlink()
	} else {
		c.content = []byte(content[:i+1])
		p.finalize(c, p.lineNo-2)
	}
	p.tip = t
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// delimRow parses "| :--- | ---: | :-: |" into column alignments.
func delimRow(s string) ([]byte, bool) {
	cells := splitRow(s)
	if len(cells) == 0 {
		return nil, false
	}
	align := make([]byte, len(cells))
	for i, c := range cells {
		l, r := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
		dashes := strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if dashes == "" || strings.Trim(dashes, "-") != "" {
			return nil, false
		}
		switch {
		case l && r:
			align[i] = 'c'
		case r:
			align[i] = 'r'
		case l:
			align[i] = 'l'
		}
	}
	return align, true
}

// splitRow splits a row on unescaped pipes, dropping the optional outer ones.
func splitRow(s string) []string {
	s = strings.Trim(s, " \t")
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, s[start:i])
			start = i + 1
		}
	}
	cells = append(cells, s[start:])
	for i, c := range cells {
		cells[i] = strings.ReplaceAll(strings.Trim(c, " \t"), `\|`, "|")
	}
	return cells
}

func finalizeTable(t *node) {
	for _, ln := range strings.Split(string(t.content), "\n") {
		if strings.Trim(ln, " \t") == "" {
			continue
		}
		row := splitRow(ln)
		for len(row) < len(t.align) {
			row = append(row, "")
		}
		t.rows = append(t.rows, row[:len(t.align)])
	}
	t.content = nil
}

func (r *renderer) table(t *node) {
	r.cr()
	r.open("table", t)
	r.lit("\n<thead>\n")
	r.row("th", t, t.rows[0])
	r.lit("</thead>\n")
	if len(t.rows) > 1 {
		r.lit("<tbody>\n")
		for _, row := range t.rows[1:] {
			r.row("td", t, row)
		}
		r.lit("</tbody>\n")
	}
	r.lit("</table>")
	r.cr()
}

func (r *renderer) row(tag string, t *node, cells []string) {
	r.lit("<tr>\n")
	for i, c := range cells {
		var attrs []string
		if a := map[byte]string{'l': "left", 'c': "center", 'r': "right"}[t.align[i]]; a != "" {
			attrs = []string{"align", a}
		}
		r.open(tag, nil, attrs...)
		r.inlines(&node{kind: kPara}, c)
		r.close(tag)
		r.lit("\n")
	}
	r.lit("</tr>\n")
}
