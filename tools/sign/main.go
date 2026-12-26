// sign makes and checks the signature on a release's SHA256SUMS (PLAN §7,
// P6; T6.2). It writes OpenBSD signify's Ed25519 formats, so a release can
// be checked with this tool or with `signify -V`, and it needs only the
// standard library. Secret keys are stored unencrypted (signify -n): the
// release key lives in a CI secret, and signify's passphrase KDF
// (bcrypt_pbkdf) isn't in the standard library.
//
//	sign -G -p sumi.pub -s sumi.sec [-c comment]   make a key pair
//	sign -S -s sumi.sec -m SHA256SUMS [-x sig]     sign (-s - reads stdin)
//	sign -V -p sumi.pub -m SHA256SUMS [-x sig]     check a signature
//	sign -C -p sumi.pub -x SHA256SUMS.sig [file…]  check it, then the sums
package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	comment = "untrusted comment: "
	alg     = "Ed"
	kdf     = "BK"
	maxFile = 1 << 20 // keys and signatures are tiny; SHA256SUMS is a few KB
)

// The three signify blobs, before base64.
type (
	publicKey struct {
		keynum [8]byte
		key    ed25519.PublicKey
	}
	secretKey struct {
		keynum [8]byte
		key    ed25519.PrivateKey
	}
	signature struct {
		keynum [8]byte
		sig    []byte
	}
)

func main() {
	var (
		gen, sgn, ver, chk     bool
		pub, sec, msg, sigPath string
		note                   string
	)
	flag.BoolVar(&gen, "G", false, "generate a key pair")
	flag.BoolVar(&sgn, "S", false, "sign a message")
	flag.BoolVar(&ver, "V", false, "verify a signature")
	flag.BoolVar(&chk, "C", false, "verify a signed SHA256SUMS, then the files it lists")
	flag.StringVar(&pub, "p", "", "public key file")
	flag.StringVar(&sec, "s", "", "secret key file (- for stdin)")
	flag.StringVar(&msg, "m", "", "message file")
	flag.StringVar(&sigPath, "x", "", "signature file (default: message.sig)")
	flag.StringVar(&note, "c", "sumi release key", "comment for -G")
	flag.Parse()
	var err error
	switch {
	case gen && pub != "" && sec != "":
		err = generate(pub, sec, note)
	case sgn && sec != "" && msg != "":
		err = signFile(sec, msg, or(sigPath, msg+".sig"), os.Stdin)
	case ver && pub != "" && msg != "":
		err = verifyFile(pub, msg, or(sigPath, msg+".sig"))
		if err == nil {
			fmt.Println("Signature Verified")
		}
	case chk && pub != "" && sigPath != "":
		err = check(os.Stdout, pub, sigPath, flag.Args())
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sign:", err)
		os.Exit(1)
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func generate(pubPath, secPath, note string) error {
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	var keynum [8]byte
	if _, err := rand.Read(keynum[:]); err != nil {
		return err
	}
	// The secret key first, so a failure never leaves a public key whose
	// secret is gone. O_EXCL: never overwrite a key.
	if err := create(secPath, 0o600, encodeSecret(secretKey{keynum, sk}, note+" secret key")); err != nil {
		return err
	}
	return create(pubPath, 0o644, encodePublic(publicKey{keynum, pk}, note+" public key"))
}

func create(path string, mode os.FileMode, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func signFile(secPath, msgPath, sigPath string, stdin io.Reader) error {
	var raw []byte
	var err error
	if secPath == "-" {
		raw, err = io.ReadAll(io.LimitReader(stdin, maxFile))
	} else {
		raw, err = readSmall(secPath)
	}
	if err != nil {
		return err
	}
	sk, err := decodeSecret(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", secPath, err)
	}
	m, err := readSmall(msgPath)
	if err != nil {
		return err
	}
	s := signature{sk.keynum, ed25519.Sign(sk.key, m)}
	pub := "sumi.pub" // what signify's comment names: the secret key's name with .pub
	if secPath != "-" {
		pub = strings.TrimSuffix(filepath.Base(secPath), ".sec") + ".pub"
	}
	return os.WriteFile(sigPath, encodeSignature(s, "verify with "+pub), 0o644)
}

func verifyFile(pubPath, msgPath, sigPath string) error {
	m, err := readSmall(msgPath)
	if err != nil {
		return err
	}
	return verifyBytes(pubPath, sigPath, m)
}

func verifyBytes(pubPath, sigPath string, m []byte) error {
	raw, err := readSmall(pubPath)
	if err != nil {
		return err
	}
	pk, err := decodePublic(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", pubPath, err)
	}
	if raw, err = readSmall(sigPath); err != nil {
		return err
	}
	s, err := decodeSignature(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", sigPath, err)
	}
	return verify(pk, s, m)
}

func verify(pk publicKey, s signature, m []byte) error {
	if pk.keynum != s.keynum {
		return errors.New("signature made with a different key")
	}
	if !ed25519.Verify(pk.key, m, s.sig) {
		return errors.New("signature verification failed")
	}
	return nil
}

// check verifies sigPath over the SHA256SUMS beside it (its name without
// .sig), then each file the sums list, or only those named. The files are
// opened through an os.Root at the sums' directory, so a line can name
// nothing outside it.
func check(w io.Writer, pubPath, sigPath string, only []string) error {
	sums := strings.TrimSuffix(sigPath, ".sig")
	if sums == sigPath {
		return fmt.Errorf("%s: want a name ending in .sig", sigPath)
	}
	m, err := readSmall(sums)
	if err != nil {
		return err
	}
	if err := verifyBytes(pubPath, sigPath, m); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: signature verified\n", filepath.Base(sums))
	want, err := parseSums(m)
	if err != nil {
		return fmt.Errorf("%s: %w", sums, err)
	}
	names := only
	if len(names) == 0 {
		for _, e := range want {
			names = append(names, e.name)
		}
	}
	root, err := os.OpenRoot(filepath.Dir(sums))
	if err != nil {
		return err
	}
	defer root.Close()
	byName := map[string]string{}
	for _, e := range want {
		byName[e.name] = e.sum
	}
	bad := 0
	for _, n := range names {
		sum, ok := byName[n]
		if !ok {
			fmt.Fprintf(w, "%s: not in %s\n", n, filepath.Base(sums))
			bad++
			continue
		}
		got, err := hashFile(root, n)
		switch {
		case err != nil:
			fmt.Fprintf(w, "%s: %v\n", n, err)
			bad++
		case subtle.ConstantTimeCompare([]byte(got), []byte(sum)) != 1:
			fmt.Fprintf(w, "%s: FAILED\n", n)
			bad++
		default:
			fmt.Fprintf(w, "%s: OK\n", n)
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d of %d files failed", bad, len(names))
	}
	return nil
}

type sumLine struct{ sum, name string }

// parseSums reads sha256sum's output: 64 hex digits, a space, then a
// space (text mode) or '*' (binary mode), then a bare file name.
func parseSums(b []byte) ([]sumLine, error) {
	var out []sumLine
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			continue
		}
		if len(line) < 67 || line[64] != ' ' || line[65] != ' ' && line[65] != '*' {
			return nil, fmt.Errorf("line %d: not a sha256sum line", n)
		}
		sum, name := line[:64], line[66:]
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if name != filepath.Base(name) || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return nil, fmt.Errorf("line %d: %q is not a plain file name", n, name)
		}
		out = append(out, sumLine{strings.ToLower(sum), name})
	}
	return out, sc.Err()
}

func hashFile(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err == nil && len(b) > maxFile {
		err = fmt.Errorf("%s: larger than %d bytes", path, maxFile)
	}
	return b, err
}

// A signify file is a comment line, then one line of base64.
func encode(note string, blob []byte) []byte {
	return []byte(comment + note + "\n" + base64.StdEncoding.EncodeToString(blob) + "\n")
}

func decode(b []byte, size int) ([]byte, error) {
	s := string(b)
	if !strings.HasPrefix(s, comment) {
		return nil, errors.New("no untrusted comment line")
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return nil, errors.New("no data line")
	}
	data := strings.TrimRight(s[nl+1:], "\r\n")
	if strings.ContainsAny(data, "\r\n") {
		return nil, errors.New("more than one data line")
	}
	blob, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	if len(blob) != size {
		return nil, fmt.Errorf("%d bytes of data, want %d", len(blob), size)
	}
	if string(blob[:2]) != alg {
		return nil, fmt.Errorf("algorithm %q, want %q", blob[:2], alg)
	}
	return blob, nil
}

func encodePublic(k publicKey, note string) []byte {
	return encode(note, cat([]byte(alg), k.keynum[:], k.key))
}

func decodePublic(b []byte) (publicKey, error) {
	blob, err := decode(b, 2+8+ed25519.PublicKeySize)
	if err != nil {
		return publicKey{}, err
	}
	var k publicKey
	copy(k.keynum[:], blob[2:10])
	k.key = ed25519.PublicKey(blob[10:])
	return k, nil
}

func encodeSignature(s signature, note string) []byte {
	return encode(note, cat([]byte(alg), s.keynum[:], s.sig))
}

func decodeSignature(b []byte) (signature, error) {
	blob, err := decode(b, 2+8+ed25519.SignatureSize)
	if err != nil {
		return signature{}, err
	}
	var s signature
	copy(s.keynum[:], blob[2:10])
	s.sig = blob[10:]
	return s, nil
}

// The secret key: alg, kdf alg, kdf rounds (big-endian; 0 = no
// passphrase), salt, the first 8 bytes of SHA-512 of the key, keynum, key.
func encodeSecret(k secretKey, note string) []byte {
	salt := make([]byte, 16)
	rand.Read(salt) // unused with 0 rounds, but signify writes one
	sum := sha512.Sum512(k.key)
	return encode(note, cat([]byte(alg), []byte(kdf), []byte{0, 0, 0, 0}, salt, sum[:8], k.keynum[:], k.key))
}

func decodeSecret(b []byte) (secretKey, error) {
	blob, err := decode(b, 2+2+4+16+8+8+ed25519.PrivateKeySize)
	if err != nil {
		return secretKey{}, err
	}
	if string(blob[2:4]) != kdf {
		return secretKey{}, fmt.Errorf("kdf %q, want %q", blob[2:4], kdf)
	}
	if binary.BigEndian.Uint32(blob[4:8]) != 0 {
		return secretKey{}, errors.New("the key has a passphrase; this tool reads only keys made without one (signify -n)")
	}
	var k secretKey
	copy(k.keynum[:], blob[32:40])
	k.key = ed25519.PrivateKey(append([]byte(nil), blob[40:]...))
	sum := sha512.Sum512(k.key)
	if !bytes.Equal(sum[:8], blob[24:32]) {
		return secretKey{}, errors.New("checksum mismatch: the key is damaged")
	}
	// An Ed25519 private key holds its public half; a key whose halves
	// disagree would sign with one and claim the other.
	if !bytes.Equal(ed25519.NewKeyFromSeed(k.key.Seed()), k.key) {
		return secretKey{}, errors.New("public half doesn't match the seed")
	}
	return k, nil
}

func cat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}
