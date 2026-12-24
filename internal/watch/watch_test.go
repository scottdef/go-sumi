package watch

import "testing"

func TestSkip(t *testing.T) {
	for p, want := range map[string]bool{".git": true, "a/.git/HEAD": true, ".sumi-trash/1-a": true,
		"a.md": false, "docs/x.md": false, ".github/ci.yml": false, ".gitignore": false} {
		if skip(p) != want {
			t.Errorf("skip(%q) = %v", p, !want)
		}
	}
}
