package main

import (
	"html/template"
	"net/http"
)

var t = template.Must(template.New("x").Parse(`<p>{{.}}</p>`))

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { t.Execute(w, r.URL.Path) })
	http.ListenAndServe("127.0.0.1:18082", nil)
}
