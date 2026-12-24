// sizegate fails the build when a binary outgrows budget.txt.
// Usage: sizegate budget.txt dist/   (prints a CSV row per file on stdout)
package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		os.Stderr.WriteString("usage: sizegate budget.txt dir\n")
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		die(err)
	}
	failed := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fld := strings.Fields(sc.Text())
		if len(fld) != 2 || strings.HasPrefix(fld[0], "#") {
			continue
		}
		max, err := strconv.ParseInt(fld[1], 10, 64)
		if err != nil {
			die(err)
		}
		fi, err := os.Stat(filepath.Join(os.Args[2], fld[0]))
		if err != nil {
			os.Stderr.WriteString("sizegate: missing " + fld[0] + "\n")
			failed = true
			continue
		}
		verdict := "ok"
		if fi.Size() > max {
			verdict, failed = "OVER", true
		}
		os.Stdout.WriteString(fld[0] + "," + strconv.FormatInt(fi.Size(), 10) + "," + fld[1] + "," + verdict + "\n")
	}
	if failed {
		os.Exit(1)
	}
}

func die(err error) { os.Stderr.WriteString("sizegate: " + err.Error() + "\n"); os.Exit(2) }
