package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	fmt.Println("hi")
	if len(os.Args) > 1 {
		time.Sleep(time.Hour)
	}
}
