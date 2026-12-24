// full links everything the 32 MiB budget allows, as an upper bound for sumi.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"html/template"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

var page = template.Must(template.New("p").Parse(`<!doctype html><title>{{.T}}</title><pre>{{.B}}</pre>`))

type big struct{}

func (big) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func main() {
	addr := flag.String("addr", "127.0.0.1:18090", "")
	flag.Parse()
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(24 << 20)
	debug.SetGCPercent(50)
	root, err := os.OpenRoot(".")
	if err != nil {
		panic(err)
	}
	re := regexp.MustCompile(`(?i)todo`)
	mux := http.DefaultServeMux // init() in other files adds to it
	mux.Handle("/fs/", http.StripPrefix("/fs/", http.FileServerFS(root.FS())))
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		src, _ := format.Source([]byte("package x\nfunc  f( ){}\n"))
		page.Execute(w, map[string]any{"T": rand.Text(), "B": string(src) + fmt.Sprint(re.MatchString("TODO"))})
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"t": time.Now(), "args": os.Args})
	})
	mux.HandleFunc("/gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		io.Copy(z, strings.NewReader(strings.Repeat("sumi ", 1e4)))
		z.Close()
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) { // 100 MiB, streamed
		http.ServeContent(w, r, "big.bin", time.Time{}, io.NewSectionReader(readerAt{}, 0, 100<<20))
	})
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) {
		_, f, _ := image.DecodeConfig(bytes.NewReader(nil))
		w.Write([]byte(f))
	})
	_ = exec.Command
	http.ListenAndServe(*addr, mux)
}

type readerAt struct{}

func (readerAt) ReadAt(p []byte, off int64) (int, error) { clear(p); return len(p), nil }
