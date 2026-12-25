//go:build !glass

package main

import (
	"fmt"
	"io"
)

const glassBuilt = false

// The plain sumi leaves glass out to stay inside its 16 MiB; sumi-glass,
// built with -tags glass, has it.
func cmdGlass(args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "sumi glass: this sumi is built without glass; use the sumi-glass binary (go build -tags glass)")
	return 1
}
