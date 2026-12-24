package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// What an archive holds:
//
//	ihcd             the control program
//	ihc/…            kernel, startup system and the files for the installer
//	Drivers/…        the drivers that fit the kernel
var reMember = regexp.MustCompile(`^(ihcd|ihc/[A-Za-z0-9][A-Za-z0-9._-]*|Drivers/[A-Za-z0-9._+/ -]+)$`)

func okMember(name string) bool {
	return reMember.MatchString(name) && path.Clean(name) == name && !strings.Contains(name, "..")
}

// Unpack writes the archive's files where place says ("" = leave out) and returns the
// checksum of each file written, by its path on the disk. The caller reads them back.
func Unpack(ctx context.Context, archive string, place func(name string) string, progress func(done int64)) (map[string]string, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	sums, total, buf := map[string]string{}, int64(0), make([]byte, 256<<10)
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if err == io.EOF {
			return sums, nil
		}
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !okMember(h.Name) {
			return nil, fmt.Errorf("unexpected entry %q in the update", h.Name)
		}
		if total += h.Size; total > 2*maxFile {
			return nil, errors.New("the update is too large")
		}
		dst := place(h.Name)
		if dst == "" {
			continue
		}
		if _, twice := sums[dst]; twice {
			return nil, fmt.Errorf("%q is in the update twice", h.Name)
		}
		if sums[dst], err = writeFile(dst, r, buf); err != nil {
			return nil, err
		}
		if progress != nil {
			progress(total)
		}
	}
}

func writeFile(dst string, r io.Reader, buf []byte) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.CopyBuffer(io.MultiWriter(f, h), struct{ io.Reader }{r}, buf)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return hex.EncodeToString(h.Sum(nil)), err
}

// File is one file to pack.
type File struct{ Name, Path string }

// Pack makes an archive. The same files give the same archive.
func Pack(w io.Writer, files []File) (unpacked int64, err error) {
	z, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	t := tar.NewWriter(z)
	for _, f := range files {
		if !okMember(f.Name) {
			return 0, fmt.Errorf("%q cannot be part of an update", f.Name)
		}
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return 0, err
		}
		unpacked += int64(len(b))
		if err := t.WriteHeader(&tar.Header{Name: f.Name, Mode: 0o644, Size: int64(len(b)), Format: tar.FormatUSTAR}); err != nil {
			return 0, err
		}
		if _, err := t.Write(b); err != nil {
			return 0, err
		}
	}
	if err := t.Close(); err != nil {
		return 0, err
	}
	return unpacked, z.Close()
}
