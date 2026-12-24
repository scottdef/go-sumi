//go:build go1.25

package root

// When the version cap moves to 1.25+, the sandbox closes completely.
func (t *Root) rename(from, to string) error { return t.r.Rename(from, to) }
