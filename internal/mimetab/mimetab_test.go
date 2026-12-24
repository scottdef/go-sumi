package mimetab

import "testing"

func TestEveryEntry(t *testing.T) {
	const u = "; charset=utf-8"
	want := map[string]string{
		".html": "text/html" + u, ".htm": "text/html" + u, ".css": "text/css" + u,
		".js": "text/javascript" + u, ".mjs": "text/javascript" + u, ".json": "application/json" + u,
		".map": "application/json" + u, ".wasm": "application/wasm", ".xml": "application/xml" + u,
		".webmanifest": "application/manifest+json" + u,
		".md":          "text/markdown" + u, ".txt": "text/plain" + u, ".csv": "text/csv" + u,
		".go": "text/plain" + u, ".c": "text/plain" + u, ".h": "text/plain" + u, ".py": "text/plain" + u,
		".sh": "text/plain" + u, ".toml": "text/plain" + u, ".yaml": "text/plain" + u, ".yml": "text/plain" + u,
		".mod": "text/plain" + u, ".sum": "text/plain" + u, ".ts": "text/plain" + u,
		".svg": "image/svg+xml" + u, ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
		".gif": "image/gif", ".webp": "image/webp", ".ico": "image/x-icon", ".avif": "image/avif",
		".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
		".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
		".wav": "audio/wav", ".flac": "audio/flac",
		".pdf": "application/pdf", ".zip": "application/zip", ".gz": "application/gzip",
		".tar": "application/x-tar",
	}
	if len(want) != len(types) {
		t.Fatalf("table has %d entries, test expects %d", len(types), len(want))
	}
	for ext, w := range want {
		if got := TypeOf("dir/file" + ext); got != w {
			t.Errorf("TypeOf(%q) = %q, want %q", ext, got, w)
		}
	}
}

func TestEdges(t *testing.T) {
	cases := map[string]string{
		"README":          Default,
		"x.unknownext":    Default,
		"PHOTO.JPG":       "image/jpeg",
		"a.tar.gz":        "application/gzip",
		".hidden":         Default,
		"dir.md/notes":    Default,
		"index.HTML":      "text/html; charset=utf-8",
		"weird.name.json": "application/json; charset=utf-8",
	}
	for name, w := range cases {
		if got := TypeOf(name); got != w {
			t.Errorf("TypeOf(%q) = %q, want %q", name, got, w)
		}
	}
	if !IsText("a.go") || IsText("a.png") || IsText("a") {
		t.Error("IsText")
	}
}
