package ctl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Info is what a running sumi publishes so `sumi ctl` can reach it: the
// UI address and the session cookie that guard wants. The file holding it
// is the credential, hence mode 0600 in a 0700 directory.
type Info struct {
	Addr, Cookie, Token, Dir string
	PID                      int
	path                     string
	mtime                    time.Time
}

// RunDir is $XDG_RUNTIME_DIR/sumi, or the user cache directory's sumi/run.
// It is created 0700, and tightened if it already exists.
func RunDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	sub := "sumi"
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			return "", fmt.Errorf("ctl: no runtime or cache directory: %w", err)
		}
		sub = filepath.Join("sumi", "run")
	}
	dir := filepath.Join(base, sub)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("ctl: %w", err)
	}
	if fi, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("ctl: %w", err)
	} else if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", fmt.Errorf("ctl: %s is open to others: %w", dir, err)
		}
	}
	return dir, nil
}

// Publish writes i to RunDir/<pid>, 0600, and returns the function that
// removes it.
func Publish(i Info) (remove func(), err error) {
	dir, err := RunDir()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(dir, strconv.Itoa(i.PID))
	os.Remove(p) // left by an earlier process with the same pid
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("ctl: %w", err)
	}
	_, err = fmt.Fprintf(f, "addr %s\ncookie %s\ntoken %s\ndir %s\npid %d\n", i.Addr, i.Cookie, i.Token, i.Dir, i.PID)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return nil, fmt.Errorf("ctl: %w", err)
	}
	return func() { os.Remove(p) }, nil
}

func parseInfo(r io.Reader) (Info, error) {
	var i Info
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		switch k {
		case "addr":
			i.Addr = v
		case "cookie":
			i.Cookie = v
		case "token":
			i.Token = v
		case "dir":
			i.Dir = v
		case "pid":
			i.PID, _ = strconv.Atoi(v)
		}
	}
	if i.Addr == "" || i.Cookie == "" || i.Token == "" {
		return i, errors.New("incomplete")
	}
	return i, sc.Err()
}

// Running lists the published instances, newest first.
func Running() ([]Info, error) {
	dir, err := RunDir()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("ctl: %w", err)
	}
	var out []Info
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil || !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		i, err := parseInfo(f)
		fi, _ := f.Stat()
		f.Close()
		if err != nil {
			continue
		}
		i.path = p
		if fi != nil {
			i.mtime = fi.ModTime()
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].mtime.After(out[b].mtime) })
	return out, nil
}

// Pick chooses the instance for cwd: the given pid, else the one whose tree
// holds cwd most closely, else the newest.
func Pick(all []Info, pid int, cwd string) (Info, error) {
	if len(all) == 0 {
		return Info{}, errors.New("no running sumi found")
	}
	if pid != 0 {
		for _, i := range all {
			if i.PID == pid {
				return i, nil
			}
		}
		return Info{}, fmt.Errorf("no running sumi with pid %d", pid)
	}
	best, bestLen := all[0], -1
	for _, i := range all {
		if rel, err := filepath.Rel(i.Dir, cwd); err == nil && !strings.HasPrefix(rel, "..") && len(i.Dir) > bestLen {
			best, bestLen = i, len(i.Dir)
		}
	}
	return best, nil
}

// Send posts lines to i's /ctl and copies the answer to w. It reports
// whether every command succeeded.
func Send(i Info, lines []string, asJSON bool, w io.Writer) (bool, error) {
	req, err := http.NewRequest("POST", "http://"+i.Addr+"/ctl", strings.NewReader(strings.Join(lines, "\n")+"\n"))
	if err != nil {
		return false, err
	}
	req.Header.Set("X-Sumi", "1")
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.AddCookie(&http.Cookie{Name: i.Cookie, Value: i.Token})
	if asJSON {
		req.Header.Set("Accept", "application/json")
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return false, fmt.Errorf("ctl: sumi (pid %d) did not answer: %w", i.PID, err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(w, resp.Body); err != nil {
		return false, err
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return true, nil
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return false, nil // the failing command's message is in the output
	}
	return false, fmt.Errorf("ctl: %s", resp.Status)
}
