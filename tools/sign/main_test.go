package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func keys(t *testing.T) (dir, pub, sec string) {
	t.Helper()
	dir = t.TempDir()
	pub, sec = filepath.Join(dir, "test.pub"), filepath.Join(dir, "test.sec")
	if err := generate(pub, sec, "test"); err != nil {
		t.Fatal(err)
	}
	return
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func blob(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) != 3 || lines[2] != "" || !strings.HasPrefix(lines[0], "untrusted comment: ") {
		t.Fatalf("%s is not two lines: %q", path, b)
	}
	d, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The files have signify's layout, byte for byte (signify.c's structs).
func TestFormat(t *testing.T) {
	dir, pub, sec := keys(t)
	p, s := blob(t, pub), blob(t, sec)
	if len(p) != 42 || string(p[:2]) != "Ed" {
		t.Fatalf("public key: %d bytes, %q", len(p), p[:2])
	}
	if len(s) != 104 || string(s[:4]) != "EdBK" || binary.BigEndian.Uint32(s[4:8]) != 0 {
		t.Fatalf("secret key: %d bytes, %q, rounds %d", len(s), s[:4], binary.BigEndian.Uint32(s[4:8]))
	}
	if !bytes.Equal(p[2:10], s[32:40]) {
		t.Errorf("keynums differ")
	}
	if !bytes.Equal(ed25519.PrivateKey(s[40:]).Public().(ed25519.PublicKey), p[10:]) {
		t.Errorf("public key isn't the secret key's")
	}
	if fi, _ := os.Stat(sec); fi.Mode().Perm() != 0o600 {
		t.Errorf("secret key mode %v", fi.Mode().Perm())
	}
	m := filepath.Join(dir, "SHA256SUMS")
	write(t, m, "hello\n")
	if err := signFile(sec, m, m+".sig", nil); err != nil {
		t.Fatal(err)
	}
	sig := blob(t, m+".sig")
	if len(sig) != 74 || string(sig[:2]) != "Ed" || !bytes.Equal(sig[2:10], p[2:10]) {
		t.Fatalf("signature: %d bytes", len(sig))
	}
	if !ed25519.Verify(p[10:], []byte("hello\n"), sig[10:]) {
		t.Errorf("not an Ed25519 signature of the message itself")
	}
	if b, _ := os.ReadFile(m + ".sig"); !strings.HasPrefix(string(b), "untrusted comment: verify with test.pub\n") {
		t.Errorf("comment %q", b)
	}
}

func TestRoundTrip(t *testing.T) {
	dir, pub, sec := keys(t)
	m := filepath.Join(dir, "msg")
	write(t, m, "message")
	if err := signFile(sec, m, m+".sig", nil); err != nil {
		t.Fatal(err)
	}
	if err := verifyFile(pub, m, m+".sig"); err != nil {
		t.Fatal(err)
	}
	// Ed25519 is deterministic: the same key and message give the same
	// signature, whether the key comes from a file or stdin.
	first := blob(t, m+".sig")
	raw, _ := os.ReadFile(sec)
	if err := signFile("-", m, m+".sig", bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(blob(t, m+".sig"), first) {
		t.Errorf("signing from stdin gave another signature")
	}
	write(t, m, "messagE")
	if err := verifyFile(pub, m, m+".sig"); err == nil {
		t.Error("a changed message verified")
	}
	_, pub2, _ := keys(t)
	write(t, m, "message")
	if err := verifyFile(pub2, m, m+".sig"); err == nil || !strings.Contains(err.Error(), "different key") {
		t.Errorf("another key: %v", err)
	}
	if err := generate(pub, sec, "again"); err == nil {
		t.Error("generate overwrote a key")
	}
}

func TestBadFiles(t *testing.T) {
	dir, pub, sec := keys(t)
	raw, _ := os.ReadFile(sec)
	s := blob(t, sec)
	enc := func(b []byte) []byte { return encode("x", b) }
	flip := func(i int) []byte { c := append([]byte(nil), s...); c[i] ^= 1; return enc(c) }
	rounds := append([]byte(nil), s...)
	rounds[7] = 42
	for name, b := range map[string][]byte{
		"no comment":  raw[bytes.IndexByte(raw, '\n')+1:],
		"short":       enc(s[:100]),
		"rounds":      enc(rounds),
		"checksum":    flip(30),
		"key":         flip(50),
		"public half": flip(100),
		"algorithm":   flip(0),
		"kdf":         flip(2),
		"two lines":   append(append([]byte(nil), raw...), "QUFB\n"...),
		"not base64":  []byte("untrusted comment: x\n!!!\n"),
	} {
		if _, err := decodeSecret(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := decodePublic(raw); err == nil {
		t.Error("a secret key read as a public key")
	}
	if _, err := decodeSecret(func() []byte { b, _ := os.ReadFile(pub); return b }()); err == nil {
		t.Error("a public key read as a secret key")
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, make([]byte, maxFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := signFile(sec, big, big+".sig", nil); err == nil {
		t.Error("signed a message over the limit")
	}
}

func sumsOf(t *testing.T, dir string, files map[string]string) string {
	var b strings.Builder
	for _, n := range []string{"a", "b.exe"} {
		write(t, filepath.Join(dir, n), files[n])
		h := sha256.Sum256([]byte(files[n]))
		b.WriteString(hex.EncodeToString(h[:]) + "  " + n + "\n")
	}
	return b.String()
}

func TestCheck(t *testing.T) {
	dir, pub, sec := keys(t)
	sums := filepath.Join(dir, "SHA256SUMS")
	write(t, sums, sumsOf(t, dir, map[string]string{"a": "one", "b.exe": "two"}))
	if err := signFile(sec, sums, sums+".sig", nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := check(&out, pub, sums+".sig", nil); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if out.String() != "SHA256SUMS: signature verified\na: OK\nb.exe: OK\n" {
		t.Errorf("output %q", out.String())
	}
	out.Reset()
	if err := check(&out, pub, sums+".sig", []string{"b.exe", "c"}); err == nil || !strings.Contains(out.String(), "c: not in SHA256SUMS") {
		t.Errorf("a file not listed: %v %q", err, out.String())
	}
	write(t, filepath.Join(dir, "a"), "One")
	out.Reset()
	if err := check(&out, pub, sums+".sig", nil); err == nil || !strings.Contains(out.String(), "a: FAILED") {
		t.Errorf("a changed file: %v %q", err, out.String())
	}
	write(t, sums, strings.Replace(sumsOf(t, dir, map[string]string{"a": "One", "b.exe": "two"}), "\n", "\r\n", 1))
	if err := check(&out, pub, sums+".sig", nil); err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Errorf("changed sums: %v", err)
	}
	if err := check(&out, pub, sums, nil); err == nil {
		t.Error("a signature name without .sig")
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	got, err := parseSums([]byte(h + "  a\n" + strings.ToUpper(h) + " *b c\r\n\n"))
	if err != nil || len(got) != 2 || got[1].name != "b c" || got[1].sum != h {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{h + " a", h + "  ../x", h + "  /etc/passwd", h + `  a\b`, h + "  .", h + "  ..",
		h[:63] + "g  a", h + "\ta", "short"} {
		if _, err := parseSums([]byte(bad + "\n")); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func FuzzDecode(f *testing.F) {
	_, pub, sec := func() (string, string, string) {
		dir := f.TempDir()
		pub, sec := filepath.Join(dir, "f.pub"), filepath.Join(dir, "f.sec")
		if err := generate(pub, sec, "fuzz"); err != nil {
			f.Fatal(err)
		}
		return dir, pub, sec
	}()
	for _, p := range []string{pub, sec} {
		b, _ := os.ReadFile(p)
		f.Add(b)
	}
	f.Add([]byte("untrusted comment: \n\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		decodePublic(b)
		decodeSignature(b)
		if k, err := decodeSecret(b); err == nil && len(k.key) != ed25519.PrivateKeySize {
			t.Fatalf("key of %d bytes", len(k.key))
		}
		parseSums(b)
	})
}
