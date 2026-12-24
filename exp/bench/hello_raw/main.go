package main

import (
	"os"
	"time"
)

func main() {
	os.Stdout.WriteString("hi\n")
	if len(os.Args) > 1 {
		time.Sleep(time.Hour)
	}
}
