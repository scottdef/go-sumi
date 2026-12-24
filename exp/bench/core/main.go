package main

import (
	"bufio"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "unsafe"
)

func main() {
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(4 << 20)
	r, err := os.OpenRoot(".")
	if err != nil {
		os.Exit(1)
	}
	fd, _ := syscall.InotifyInit1(syscall.IN_CLOEXEC)
	_ = fd
	es, _ := fs.ReadDir(r.FS(), ".")
	names := []string{}
	for _, e := range es {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	_ = filepath.Join(names...)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() {
		c, _ := ln.Accept()
		b := bufio.NewReader(c)
		s, _ := b.ReadString(10)
		c.Write([]byte(strings.ToUpper(s) + strconv.Itoa(len(s)) + time.Now().String()))
	}()

}
