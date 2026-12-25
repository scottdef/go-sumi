package html

import (
	"bufio"
	"io"
	"strings"
)

// Render writes n and its subtree as HTML. It writes what sumi's Markdown
// writes, so a tree parsed from md's output renders back to the same
// bytes: text escapes &, <, > and "; br, hr and img close as "<br />", as
// CommonMark's do, and the other void elements as "<input>", as GFM's do.
func Render(w io.Writer, n *Node) error {
	bw := bufio.NewWriter(w)
	render(bw, n)
	return bw.Flush()
}

// RenderChildren writes n's children, not n itself: the inverse of
// ParseFragment.
func RenderChildren(w io.Writer, n *Node) error {
	bw := bufio.NewWriter(w)
	for c := n.FirstChild; c != nil; c = c.Next {
		render(bw, c)
	}
	return bw.Flush()
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func render(w *bufio.Writer, n *Node) {
	switch n.Type {
	case Document:
		for c := n.FirstChild; c != nil; c = c.Next {
			render(w, c)
		}
	case Doctype:
		w.WriteString("<!DOCTYPE " + n.Data + ">")
	case Comment:
		w.WriteString("<!--" + n.Data + "-->")
	case Text:
		if p := n.Parent; p != nil && p.Type == Element && rawTags[p.Tag] == rawText || p != nil && p.Is("plaintext") {
			w.WriteString(n.Data)
		} else {
			escaper.WriteString(w, n.Data)
		}
	case Element:
		w.WriteString("<" + n.Tag)
		for _, a := range n.Attr {
			w.WriteString(" " + a.Key + `="`)
			escaper.WriteString(w, a.Val)
			w.WriteString(`"`)
		}
		if voidTags[n.Tag] {
			if n.Is("br", "hr", "img") {
				w.WriteString(" />")
			} else {
				w.WriteString(">")
			}
			return
		}
		w.WriteString(">")
		// The parser drops one newline after these start tags, so write
		// one back when the text begins with a newline of its own.
		if n.Is("pre", "listing", "textarea") && n.FirstChild != nil && n.FirstChild.Type == Text && strings.HasPrefix(n.FirstChild.Data, "\n") {
			w.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			render(w, c)
		}
		w.WriteString("</" + n.Tag + ">")
	}
}
