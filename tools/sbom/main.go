// sbom writes an SPDX 2.3 JSON bill of materials for a Go binary, from its
// build info (what `go version -m` prints) plus sbom.txt for what the build
// info can't say: licenses, and data embedded with go:embed (PLAN §8, T6.1).
//
// Usage: sbom [-version v] [-extra sbom.txt] binary > binary.spdx.json
//
// The document is reproducible: its time is SOURCE_DATE_EPOCH (release.sh
// sets it to the commit's time) and its namespace comes from the binary's
// hash, so two builds of one commit give the same bytes.
package main

import (
	"bufio"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"
)

func main() {
	version := flag.String("version", "", "version of the main module (default: from the build info)")
	extra := flag.String("extra", "sbom.txt", "licenses and embedded components")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: sbom [-version v] [-extra sbom.txt] binary > binary.spdx.json")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(os.Stdout, flag.Arg(0), *version, *extra, os.Getenv("SOURCE_DATE_EPOCH")); err != nil {
		fmt.Fprintln(os.Stderr, "sbom:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, bin, version, extraPath, epoch string) error {
	when := time.Now().UTC()
	if epoch != "" {
		s, err := strconv.ParseInt(epoch, 10, 64)
		if err != nil {
			return fmt.Errorf("SOURCE_DATE_EPOCH %q: %w", epoch, err)
		}
		when = time.Unix(s, 0).UTC()
	}
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		return err
	}
	f, err := os.Open(bin)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	var extras []component
	if extraPath != "" {
		b, err := os.ReadFile(extraPath)
		if err != nil {
			return err
		}
		if extras, err = parseExtra(string(b)); err != nil {
			return fmt.Errorf("%s: %w", extraPath, err)
		}
	}
	doc, err := build(info, filepath.Base(bin), hex.EncodeToString(h.Sum(nil)), version, when, extras)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(doc)
}

// component is a line of sbom.txt.
type component struct {
	name, version, license, when, source string
}

func parseExtra(s string) ([]component, error) {
	var cs []component
	sc := bufio.NewScanner(strings.NewReader(s))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 5 {
			return nil, fmt.Errorf("line %d: want 5 fields (name version license when source), have %d", n, len(f))
		}
		if !license.MatchString(f[2]) {
			return nil, fmt.Errorf("line %d: license %q is not an SPDX identifier", n, f[2])
		}
		cs = append(cs, component{f[0], f[1], f[2], f[3], f[4]})
	}
	return cs, sc.Err()
}

// A single SPDX license identifier or NOASSERTION; "-" is NOASSERTION.
// Expressions (AND, OR) aren't needed yet, so they're refused.
var license = regexp.MustCompile(`^(-|NOASSERTION|[A-Za-z0-9.+-]+)$`)

// SPDX 2.3, the fields sumi uses (https://spdx.github.io/spdx-spec/v2.3/).
type document struct {
	SPDXVersion       string         `json:"spdxVersion"`
	DataLicense       string         `json:"dataLicense"`
	SPDXID            string         `json:"SPDXID"`
	Name              string         `json:"name"`
	DocumentNamespace string         `json:"documentNamespace"`
	CreationInfo      creationInfo   `json:"creationInfo"`
	Packages          []pkg          `json:"packages"`
	Relationships     []relationship `json:"relationships"`
}

type creationInfo struct {
	Created  string   `json:"created"`
	Creators []string `json:"creators"`
}

type pkg struct {
	Name             string        `json:"name"`
	SPDXID           string        `json:"SPDXID"`
	VersionInfo      string        `json:"versionInfo,omitempty"`
	Supplier         string        `json:"supplier,omitempty"`
	Homepage         string        `json:"homepage,omitempty"`
	DownloadLocation string        `json:"downloadLocation"`
	FilesAnalyzed    bool          `json:"filesAnalyzed"`
	Checksums        []checksum    `json:"checksums,omitempty"`
	LicenseConcluded string        `json:"licenseConcluded"`
	LicenseDeclared  string        `json:"licenseDeclared"`
	CopyrightText    string        `json:"copyrightText"`
	Purpose          string        `json:"primaryPackagePurpose,omitempty"`
	Comment          string        `json:"comment,omitempty"`
	ExternalRefs     []externalRef `json:"externalRefs,omitempty"`
}

type checksum struct {
	Algorithm string `json:"algorithm"`
	Value     string `json:"checksumValue"`
}

type externalRef struct {
	Category string `json:"referenceCategory"`
	Type     string `json:"referenceType"`
	Locator  string `json:"referenceLocator"`
}

type relationship struct {
	Element string `json:"spdxElementId"`
	Type    string `json:"relationshipType"`
	Related string `json:"relatedSpdxElement"`
}

func build(info *debug.BuildInfo, file, sum, version string, when time.Time, extras []component) (*document, error) {
	if info.Main.Path == "" {
		return nil, errors.New("no main module in the build info")
	}
	if version == "" {
		version = info.Main.Version
	}
	byName := map[string]component{}
	for _, c := range extras {
		byName[c.name] = c
	}
	tags := map[string]bool{}
	var settings []string
	goos, goarch := "", ""
	for _, s := range info.Settings {
		settings = append(settings, s.Key+"="+s.Value)
		switch s.Key {
		case "-tags":
			for _, t := range strings.Split(s.Value, ",") {
				tags[t] = true
			}
		case "GOOS":
			goos = s.Value
		case "GOARCH":
			goarch = s.Value
		}
	}
	main := pkg{
		Name:             info.Main.Path,
		SPDXID:           "SPDXRef-Package-main",
		VersionInfo:      version,
		DownloadLocation: "NOASSERTION",
		Checksums:        []checksum{{"SHA256", sum}},
		Purpose:          "APPLICATION",
		Comment: fmt.Sprintf("%s, built by %s for %s/%s with %s", file, info.GoVersion, goos, goarch,
			strings.Join(settings, " ")),
	}
	main.with(byName[info.Main.Path])
	stdVer := strings.TrimPrefix(strings.Fields(info.GoVersion + " ")[0], "go")
	std := pkg{
		Name:             "stdlib",
		SPDXID:           "SPDXRef-Package-stdlib",
		VersionInfo:      "go" + stdVer,
		Supplier:         "Organization: The Go Authors",
		DownloadLocation: "NOASSERTION",
		ExternalRefs:     []externalRef{purl("stdlib", stdVer)},
		Comment:          "the Go runtime and standard library linked into the binary, as " + info.GoVersion,
	}
	std.with(byName["stdlib"])
	doc := &document{
		SPDXVersion:       "SPDX-2.3",
		DataLicense:       "CC0-1.0",
		SPDXID:            "SPDXRef-DOCUMENT",
		Name:              file,
		DocumentNamespace: "https://spdx.org/spdxdocs/" + id(file+"-"+version) + "-" + sum[:16],
		CreationInfo:      creationInfo{when.Format(time.RFC3339), []string{"Tool: sumi-sbom"}},
		Packages:          []pkg{main, std},
		Relationships: []relationship{
			{"SPDXRef-DOCUMENT", "DESCRIBES", main.SPDXID},
			{main.SPDXID, "DEPENDS_ON", std.SPDXID},
		},
	}
	deps := append([]*debug.Module(nil), info.Deps...)
	sort.Slice(deps, func(i, j int) bool { return deps[i].Path < deps[j].Path })
	for _, d := range deps {
		m, note := d, ""
		if d.Replace != nil {
			m, note = d.Replace, "replaces "+d.Path+"@"+d.Version+"; "
		}
		p := pkg{
			Name:             m.Path,
			SPDXID:           "SPDXRef-Package-go-" + id(m.Path),
			VersionInfo:      m.Version,
			DownloadLocation: "https://proxy.golang.org/" + escape(m.Path) + "/@v/" + escape(m.Version) + ".zip",
			Purpose:          "LIBRARY",
			ExternalRefs:     []externalRef{purl(m.Path, m.Version)},
			Comment:          note + "go.sum " + m.Sum,
		}
		p.with(byName[d.Path])
		doc.Packages = append(doc.Packages, p)
		doc.Relationships = append(doc.Relationships, relationship{main.SPDXID, "DEPENDS_ON", p.SPDXID})
	}
	known := map[string]bool{info.Main.Path: true, "stdlib": true}
	for _, d := range info.Deps {
		known[d.Path] = true
	}
	for _, c := range extras {
		if known[c.name] || c.version == "-" {
			continue // a license line for a module, or one not linked into this binary
		}
		if c.when != "-" && !tags[c.when] {
			continue
		}
		p := pkg{
			Name:             c.name,
			SPDXID:           "SPDXRef-Package-embedded-" + id(c.name),
			VersionInfo:      c.version,
			DownloadLocation: "NOASSERTION",
			Purpose:          "FILE",
			Comment:          "embedded as data with go:embed",
		}
		p.with(c)
		if p.Homepage != "" {
			p.DownloadLocation = p.Homepage
		}
		doc.Packages = append(doc.Packages, p)
		doc.Relationships = append(doc.Relationships, relationship{main.SPDXID, "CONTAINS", p.SPDXID})
	}
	return doc, nil
}

// with fills p's license and home page from its sbom.txt line, if any.
func (p *pkg) with(c component) {
	p.LicenseConcluded, p.LicenseDeclared, p.CopyrightText = "NOASSERTION", "NOASSERTION", "NOASSERTION"
	if c.license != "" && c.license != "-" {
		p.LicenseDeclared = c.license
	}
	if c.source != "" && c.source != "-" {
		p.Homepage = c.source
	}
}

func purl(path, version string) externalRef {
	return externalRef{"PACKAGE-MANAGER", "purl", "pkg:golang/" + path + "@" + version}
}

// id makes s fit an SPDX identifier: letters, digits, '.' and '-'.
func id(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '-'
	}, s)
}

// escape is the module proxy's case encoding: an upper-case letter becomes
// '!' and its lower case (https://go.dev/ref/mod#goproxy-protocol).
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
