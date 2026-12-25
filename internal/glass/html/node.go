// Package html parses HTML into a tree for glass: a streaming tokenizer and
// a tree builder for the subset of the WHATWG algorithm that sumi's
// Markdown output and ordinary static pages need. It never runs script.
//
// It differs from a browser in three places, each to keep it small:
// misnested formatting tags close at the first matching end tag (no
// adoption agency), foreign content (svg, math) is kept as plain elements,
// and limits on bytes, nodes and depth bound what a hostile page can cost.
package html

import (
	"errors"
	"strings"
)

// Type says what a Node is.
type Type uint8

const (
	Document Type = iota
	Element
	Text
	Comment
	Doctype
)

// Attr is one attribute. Keys are lower case; values are decoded.
type Attr struct{ Key, Val string }

// Node is one node of the tree. Tag is the lower-case element name, Data
// the text of a Text or Comment node or the name of a Doctype.
type Node struct {
	Type Type
	Tag  string
	Data string
	Attr []Attr

	Parent, FirstChild, LastChild, Prev, Next *Node
}

// Get returns the value of attribute key and whether it is present.
func (n *Node) Get(key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// Is reports whether n is an element with one of the tags.
func (n *Node) Is(tags ...string) bool {
	if n == nil || n.Type != Element {
		return false
	}
	for _, t := range tags {
		if n.Tag == t {
			return true
		}
	}
	return false
}

// Find returns the first element with tag in n's subtree, n included.
func (n *Node) Find(tag string) *Node {
	if n.Is(tag) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.Next {
		if f := c.Find(tag); f != nil {
			return f
		}
	}
	return nil
}

// TextContent is the concatenated text of n's subtree.
func (n *Node) TextContent() string {
	var b strings.Builder
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Type == Text {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.Next {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func (n *Node) appendChild(c *Node) {
	c.Parent = n
	c.Prev = n.LastChild
	if n.LastChild != nil {
		n.LastChild.Next = c
	} else {
		n.FirstChild = c
	}
	n.LastChild = c
}

func (n *Node) insertBefore(c, ref *Node) {
	if ref == nil {
		n.appendChild(c)
		return
	}
	c.Parent, c.Next, c.Prev = n, ref, ref.Prev
	if ref.Prev != nil {
		ref.Prev.Next = c
	} else {
		n.FirstChild = c
	}
	ref.Prev = c
}

// Limits bound what one parse may cost. A zero field means the default.
type Limits struct {
	MaxBytes int64 // input read
	MaxNodes int   // nodes created
	MaxDepth int   // open elements; deeper ones become siblings
}

// DefaultLimits keeps a parse inside sumi's memory budget: a node is about
// 128 bytes, so 50,000 of them is about 6 MiB.
var DefaultLimits = Limits{MaxBytes: 4 << 20, MaxNodes: 50000, MaxDepth: 256}

// ErrLimit is returned, with the tree built so far, when the input exceeds
// MaxBytes or MaxNodes.
var ErrLimit = errors.New("html: page exceeds the parse limits")

func (l Limits) orDefault() Limits {
	if l.MaxBytes <= 0 {
		l.MaxBytes = DefaultLimits.MaxBytes
	}
	if l.MaxNodes <= 0 {
		l.MaxNodes = DefaultLimits.MaxNodes
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = DefaultLimits.MaxDepth
	}
	return l
}
