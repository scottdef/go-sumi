package main

import (
	"encoding/json"
	"go/format"
	"go/scanner"
	"go/token"
	"html"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
)

var re = regexp.MustCompile(`^[a-z]+$`)

func main() {
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(8 << 20)
	root, err := os.OpenRoot(".")
	if err != nil {
		panic(err)
	}
	http.Handle("/fs/", http.StripPrefix("/fs/", http.FileServerFS(root.FS())))
	http.HandleFunc("/x", func(w http.ResponseWriter, r *http.Request) {
		b, _ := format.Source([]byte("package x\nfunc  f( ){}\n"))
		var s scanner.Scanner
		fs := token.NewFileSet()
		s.Init(fs.AddFile("", fs.Base(), len(b)), b, nil, 0)
		json.NewEncoder(w).Encode(map[string]any{"ok": re.MatchString("abc"), "src": html.EscapeString(string(b))})
	})
	http.ListenAndServe("127.0.0.1:18084", nil)
}
