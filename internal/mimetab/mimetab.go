// Package mimetab maps file extensions to media types from a fixed table, so
// every host serves the same bytes with the same type (package mime reads the
// host's mime.types files at runtime).
package mimetab

import (
	"path"
	"strings"
)

// Default is the type for any extension not in the table.
const Default = "application/octet-stream"

// types holds bare media types. Text types get "; charset=utf-8" in TypeOf.
var types = map[string]string{
	// web
	".html": "text/html", ".htm": "text/html", ".css": "text/css",
	".js": "text/javascript", ".mjs": "text/javascript", ".json": "application/json",
	".map": "application/json", ".wasm": "application/wasm", ".xml": "application/xml",
	".webmanifest": "application/manifest+json",
	// text and source
	".md": "text/markdown", ".txt": "text/plain", ".csv": "text/csv",
	".go": "text/plain", ".c": "text/plain", ".h": "text/plain", ".py": "text/plain",
	".sh": "text/plain", ".toml": "text/plain", ".yaml": "text/plain", ".yml": "text/plain",
	".mod": "text/plain", ".sum": "text/plain", ".ts": "text/plain",
	// images
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".ico": "image/x-icon", ".avif": "image/avif",
	// fonts
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	// audio and video
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
	".wav": "audio/wav", ".flac": "audio/flac",
	// documents and archives
	".pdf": "application/pdf", ".zip": "application/zip", ".gz": "application/gzip",
	".tar": "application/x-tar",
}

// TypeOf returns the Content-Type for name's extension, case-insensitively.
func TypeOf(name string) string {
	t, ok := types[strings.ToLower(path.Ext(name))]
	if !ok {
		return Default
	}
	if isText(t) {
		return t + "; charset=utf-8"
	}
	return t
}

// IsText reports whether name's type is text an editor can open.
func IsText(name string) bool {
	t, ok := types[strings.ToLower(path.Ext(name))]
	return ok && isText(t)
}

func isText(t string) bool {
	switch t {
	case "application/json", "application/xml", "image/svg+xml", "application/manifest+json":
		return true
	}
	return strings.HasPrefix(t, "text/")
}
