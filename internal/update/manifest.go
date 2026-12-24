// Package update finds, downloads and checks new versions. Installing them is done by
// internal/flashinst.
//
// A release has two files: the signed description (Name), which says what the newest
// version is, and the archive it names. The signature covers the description, and the
// description has the archive's checksum, so nothing that is not signed gets used.
package update

import (
	"bytes"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Name is the signed description's file name in a release.
const Name = "ihcore-update.txt"

const (
	sigPrefix = "signature: "
	maxText   = 64 << 10
	maxFile   = 100 << 20
)

// Manifest describes a version.
type Manifest struct {
	Version string `json:"version"` // 1.2.3
	Date    string `json:"date"`    // 2026-12-24
	// Build is the kernel's build (uname -v); drivers fit only that one.
	Build string `json:"build"`
	// UBoot is the version of U-Boot on a stick with this version. An update does not
	// change U-Boot.
	UBoot    string   `json:"uboot"`
	Notes    []string `json:"notes"`    // what is new
	File     string   `json:"file"`     // the archive
	Size     int64    `json:"size"`     // of the archive
	SHA256   string   `json:"sha256"`   // of the archive
	Unpacked int64    `json:"unpacked"` // bytes of all files in it
}

var (
	reVersion = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
	reFile    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*\.tar\.gz$`)
	reSum     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Valid checks the fields; the text comes from outside, signed or not.
func (m Manifest) Valid() error {
	switch {
	case !reVersion.MatchString(m.Version):
		return fmt.Errorf("version %q", m.Version)
	case !reFile.MatchString(m.File):
		return fmt.Errorf("file name %q", m.File)
	case !reSum.MatchString(m.SHA256):
		return errors.New("no checksum")
	case m.Size <= 0 || m.Size > maxFile || m.Unpacked <= 0 || m.Unpacked > 2*maxFile:
		return errors.New("impossible size")
	case m.Build == "":
		return errors.New("no kernel build")
	}
	return nil
}

//go:embed keys.txt
var keysTxt string

// extraKey is one more key, for trying out updates: -ldflags "-X …/update.extraKey=…"
var extraKey string

// Keys are the public keys built into this program.
func Keys() []ed25519.PublicKey { return parseKeys(keysTxt + "\n" + extraKey) }

func parseKeys(text string) (keys []ed25519.PublicKey) {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l == "" || l[0] == '#' {
			continue
		}
		if b, err := base64.StdEncoding.DecodeString(l); err == nil && len(b) == ed25519.PublicKeySize {
			keys = append(keys, b)
		}
	}
	return keys
}

// ErrSignature: not signed with one of our keys.
var ErrSignature = errors.New("the update is not signed by the makers of this program")

// Sign returns the text of the signed description.
func Sign(m Manifest, key ed25519.PrivateKey) ([]byte, error) {
	if err := m.Valid(); err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	body = append(body, '\n')
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, body))
	return append([]byte(sigPrefix+sig+"\n"), body...), nil
}

// Open checks the signature and reads the description. Nothing in the text is looked
// at before the signature fits.
func Open(text []byte, keys []ed25519.PublicKey) (Manifest, error) {
	var m Manifest
	line, body, ok := bytes.Cut(text, []byte("\n"))
	s, ok2 := strings.CutPrefix(string(line), sigPrefix)
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if !ok || !ok2 || err != nil {
		return m, ErrSignature
	}
	good := false
	for _, k := range keys {
		good = good || ed25519.Verify(k, body, sig)
	}
	if !good {
		return m, ErrSignature
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return Manifest{}, fmt.Errorf("description of the update: %w", err)
	}
	if err := m.Valid(); err != nil {
		return Manifest{}, fmt.Errorf("description of the update: %w", err)
	}
	return m, nil
}

// Newer reports whether version a comes after b. "0.3-dev" comes before "0.3.0".
func Newer(a, b string) bool {
	na, da, oka := split(a)
	nb, db, okb := split(b)
	if !oka || !okb {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return na[i] > nb[i]
		}
	}
	return !da && db
}

func split(v string) (n [3]int, dev, ok bool) {
	num, suffix, dev := strings.Cut(v, "-")
	parts := strings.Split(num, ".")
	if len(parts) > 3 || dev && suffix == "" {
		return n, dev, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, dev, false
		}
		n[i] = x
	}
	return n, dev, true
}
