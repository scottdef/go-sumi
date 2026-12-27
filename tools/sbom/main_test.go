package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

const extra = `# test
sumi    -      NOASSERTION   -      -
stdlib  -      BSD-3-Clause  -      https://go.dev/dl/
github.com/go-echarts/go-echarts/v2  -  MIT  -  https://github.com/go-echarts/go-echarts
echarts.min.js  5.4.3  Apache-2.0  -  https://github.com/apache/echarts
go-fonts  golang.org/x/image@v0.49.0  BSD-3-Clause  glass  https://go.googlesource.com/image
`

func info(tags string) *debug.BuildInfo {
	bi := &debug.BuildInfo{
		GoVersion: "go1.24.13 X:synctest",
		Path:      "sumi/cmd/sumi",
		Main:      debug.Module{Path: "sumi", Version: "(devel)"},
		Deps: []*debug.Module{{Path: "github.com/go-echarts/go-echarts/v2", Version: "v2.7.3",
			Sum: "h1:WEZEptOHVub2F11mzUlmTbk7i+yVSrL7rwpZi8F/1kY="}},
		Settings: []debug.BuildSetting{{Key: "GOOS", Value: "linux"}, {Key: "GOARCH", Value: "amd64"}},
	}
	if tags != "" {
		bi.Settings = append(bi.Settings, debug.BuildSetting{Key: "-tags", Value: tags})
	}
	return bi
}

var when = time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func doc(t *testing.T, bi *debug.BuildInfo, version string) *document {
	t.Helper()
	cs, err := parseExtra(extra)
	if err != nil {
		t.Fatal(err)
	}
	d, err := build(bi, "sumi-linux-amd64", sum, version, when, cs)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func names(d *document) []string {
	var n []string
	for _, p := range d.Packages {
		n = append(n, p.Name)
	}
	return n
}

func find(d *document, name string) pkg {
	for _, p := range d.Packages {
		if p.Name == name {
			return p
		}
	}
	return pkg{}
}

func TestBuild(t *testing.T) {
	d := doc(t, info(""), "v1.0.0")
	if got := strings.Join(names(d), " "); got != "sumi stdlib github.com/go-echarts/go-echarts/v2 echarts.min.js" {
		t.Fatalf("packages %s", got)
	}
	m := find(d, "sumi")
	if m.VersionInfo != "v1.0.0" || m.Checksums[0].Value != sum || m.LicenseDeclared != "NOASSERTION" ||
		!strings.Contains(m.Comment, "for linux/amd64") || !strings.Contains(m.Comment, "go1.24.13 X:synctest") {
		t.Errorf("main %+v", m)
	}
	std := find(d, "stdlib")
	if std.ExternalRefs[0].Locator != "pkg:golang/stdlib@1.24.13" || std.LicenseDeclared != "BSD-3-Clause" {
		t.Errorf("stdlib %+v", std)
	}
	e := find(d, "github.com/go-echarts/go-echarts/v2")
	if e.ExternalRefs[0].Locator != "pkg:golang/github.com/go-echarts/go-echarts/v2@v2.7.3" || e.LicenseDeclared != "MIT" ||
		e.DownloadLocation != "https://proxy.golang.org/github.com/go-echarts/go-echarts/v2/@v/v2.7.3.zip" ||
		!strings.Contains(e.Comment, "h1:WEZE") || e.Homepage != "https://github.com/go-echarts/go-echarts" {
		t.Errorf("go-echarts %+v", e)
	}
	js := find(d, "echarts.min.js")
	if js.LicenseDeclared != "Apache-2.0" || js.DownloadLocation != "https://github.com/apache/echarts" || js.VersionInfo != "5.4.3" {
		t.Errorf("echarts.min.js %+v", js)
	}
	rel := map[string]string{}
	for _, r := range d.Relationships {
		rel[r.Related] = r.Element + " " + r.Type
	}
	if rel["SPDXRef-Package-main"] != "SPDXRef-DOCUMENT DESCRIBES" ||
		rel[e.SPDXID] != "SPDXRef-Package-main DEPENDS_ON" || rel[js.SPDXID] != "SPDXRef-Package-main CONTAINS" {
		t.Errorf("relationships %v", rel)
	}
	if !strings.HasSuffix(d.DocumentNamespace, "/sumi-linux-amd64-v1.0.0-"+sum[:16]) || d.CreationInfo.Created != "2026-12-26T00:00:00Z" {
		t.Errorf("namespace %s, created %s", d.DocumentNamespace, d.CreationInfo.Created)
	}
}

// The fonts are listed only in a binary built with -tags glass.
func TestTags(t *testing.T) {
	d := doc(t, info("glass,other"), "")
	if f := find(d, "go-fonts"); f.VersionInfo != "golang.org/x/image@v0.49.0" || f.LicenseDeclared != "BSD-3-Clause" {
		t.Fatalf("glass build: %v", names(d))
	}
	if find(d, "sumi").VersionInfo != "(devel)" {
		t.Errorf("version not taken from the build info")
	}
	if find(doc(t, info("glassy"), ""), "go-fonts").Name != "" {
		t.Errorf("a tag matched by prefix")
	}
}

func TestReplace(t *testing.T) {
	bi := info("")
	bi.Deps[0].Replace = &debug.Module{Path: "example.com/Fork", Version: "v2.7.4"}
	p := doc(t, bi, "").Packages[2]
	if p.Name != "example.com/Fork" || !strings.HasPrefix(p.Comment, "replaces github.com/go-echarts/go-echarts/v2@v2.7.3") ||
		p.DownloadLocation != "https://proxy.golang.org/example.com/!fork/@v/v2.7.4.zip" || p.LicenseDeclared != "MIT" {
		t.Errorf("replaced %+v", p)
	}
}

// Every SPDXID is a valid identifier, and unique.
func TestIDs(t *testing.T) {
	bi := info("glass")
	bi.Deps = append(bi.Deps, &debug.Module{Path: "a.b/c_d+e", Version: "v1"})
	seen := map[string]bool{}
	valid := regexp.MustCompile(`^SPDXRef-[A-Za-z0-9.-]+$`)
	for _, p := range doc(t, bi, "").Packages {
		if !valid.MatchString(p.SPDXID) || seen[p.SPDXID] {
			t.Errorf("SPDXID %q", p.SPDXID)
		}
		seen[p.SPDXID] = true
	}
}

func TestParseExtra(t *testing.T) {
	for _, bad := range []string{"a b c d", "a b c d e f", "a - MIT AND Apache-2.0 - -", "a - (MIT) - -"} {
		if _, err := parseExtra(bad + "\n"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if cs, err := parseExtra("  # c\n\n a b - c d\n"); err != nil || len(cs) != 1 || cs[0].license != "-" {
		t.Errorf("%v %v", cs, err)
	}
}

// The repository's own sbom.txt parses, and names what the binaries embed.
func TestRepoExtra(t *testing.T) {
	b, err := os.ReadFile("../../sbom.txt")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := parseExtra(string(b))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range cs {
		got[c.name] = true
		if c.name == "sumi" && c.license != "MIT" {
			t.Errorf("sumi's license is %q, but LICENSE is MIT", c.license)
		}
	}
	for _, n := range []string{"sumi", "stdlib", "github.com/go-echarts/go-echarts/v2", "echarts.min.js", "go-fonts"} {
		if !got[n] {
			t.Errorf("sbom.txt lacks %s", n)
		}
	}
}

// run reads a real binary (this test's own) and is reproducible: the same
// binary and SOURCE_DATE_EPOCH give the same bytes.
func TestRun(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	x := filepath.Join(t.TempDir(), "sbom.txt")
	if err := os.WriteFile(x, []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	if err := run(&a, exe, "v9", x, "1798243200"); err != nil {
		t.Fatal(err)
	}
	if err := run(&b, exe, "v9", x, "1798243200"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("two runs differ")
	}
	var d map[string]any
	if err := json.Unmarshal(a.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d["spdxVersion"] != "SPDX-2.3" || d["creationInfo"].(map[string]any)["created"] != "2026-12-26T00:00:00Z" {
		t.Errorf("document %v", d)
	}
	if err := run(&a, exe, "", x, "soon"); err == nil {
		t.Error("bad SOURCE_DATE_EPOCH accepted")
	}
	if err := run(&a, x, "", "", ""); err == nil {
		t.Error("a text file read as a binary")
	}
}
