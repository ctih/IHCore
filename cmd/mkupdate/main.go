// Command mkupdate makes the two files of an update (see internal/update), and the
// key pair they are signed with.
//
//	mkupdate keygen <file>          write a new signing key to file, print the public one
//	mkupdate make -version 1.2.3 …  make the archive and its description, not signed
//	mkupdate sign <dir>             check both and sign: the last step of a release
//
// The signing key is only needed for sign, so whatever else builds a release never sees
// it. It is taken from the environment (IHC_SIGN_KEY) or a file (-key).
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ihc-fw/internal/update"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("mkupdate: ")
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "keygen":
		err = keygen(os.Args[2])
	case len(os.Args) > 2 && os.Args[1] == "make":
		err = makeUpdate(os.Args[2:])
	case len(os.Args) > 2 && os.Args[1] == "sign":
		err = sign(os.Args[2:])
	default:
		err = errors.New("usage: mkupdate keygen <file> | mkupdate make -version 1.2.3 -boot <dir> -ihcd <file> -out <dir> | mkupdate sign [-key <file>] <dir>")
	}
	if err != nil {
		log.Fatal(err)
	}
}

func keygen(file string) error {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // never over an old key
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return f.Close()
}

func readKey(file string) (ed25519.PrivateKey, error) {
	s := os.Getenv("IHC_SIGN_KEY")
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		s = string(b)
	}
	if s = strings.TrimSpace(s); s == "" {
		return nil, errors.New("there is no signing key: set IHC_SIGN_KEY or use -key")
	}
	seed, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the signing key is not valid") // and never say what it is
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func makeUpdate(args []string) error {
	fl := flag.NewFlagSet("make", flag.ExitOnError)
	version := fl.String("version", "", "version, 1.2.3")
	boot := fl.String("boot", "", "folder with ihc/ and Drivers/, as on the stick")
	ihcd := fl.String("ihcd", "", "the control program")
	uboot := fl.String("uboot", "", "version of U-Boot on the stick")
	log := fl.String("changelog", "", "CHANGELOG.md, for what is new")
	out := fl.String("out", ".", "where the files go")
	_ = fl.Parse(args)

	files := []update.File{{Name: "ihcd", Path: *ihcd}}
	for _, dir := range []string{"ihc", "Drivers"} {
		root := filepath.Join(*boot, dir)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			files = append(files, update.File{Name: dir + "/" + filepath.ToSlash(rel), Path: p})
			return err
		})
		if err != nil {
			return err
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	build, err := os.ReadFile(filepath.Join(*boot, "Drivers", "ihc-build-id"))
	if err != nil {
		return err
	}
	m := update.Manifest{Version: *version, Date: time.Now().UTC().Format(time.DateOnly), UBoot: *uboot,
		Build: strings.TrimSpace(string(build)), Notes: []string{}, File: "ihcore-" + *version + "-update.tar.gz"}
	if *log != "" {
		b, err := os.ReadFile(*log)
		if err != nil {
			return err
		}
		if m.Notes = notes(string(b), *version); len(m.Notes) == 0 {
			return fmt.Errorf("%s says nothing about version %s", *log, *version)
		}
	}

	name := filepath.Join(*out, m.File)
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if m.Unpacked, err = update.Pack(io.MultiWriter(f, h), files); err != nil {
		return err
	}
	if m.Size, err = f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	m.SHA256 = hex.EncodeToString(h.Sum(nil))
	if err := m.Valid(); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	fmt.Printf("%s: %d files, %d MB, not signed yet\n%s\n", m.File, len(files), m.Size>>20, b)
	return os.WriteFile(filepath.Join(*out, unsigned), append(b, '\n'), 0o644)
}

const unsigned = "ihcore-update.json"

func sign(args []string) error {
	fl := flag.NewFlagSet("sign", flag.ExitOnError)
	key := fl.String("key", "", "file with the signing key (default: $IHC_SIGN_KEY)")
	test := fl.Bool("test", false, "allow a key that controllers do not know")
	_ = fl.Parse(args)
	dir := fl.Arg(0)

	b, err := os.ReadFile(filepath.Join(dir, unsigned))
	if err != nil {
		return err
	}
	var m update.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	if err := m.Valid(); err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, m.File))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, f); err != nil || n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return fmt.Errorf("%s is not the file that %s describes (%v)", m.File, unsigned, err)
	}
	priv, err := readKey(*key)
	if err != nil {
		return err
	}
	if !*test && !knows(priv.Public().(ed25519.PublicKey)) {
		return errors.New("the public key is not in internal/update/keys.txt: no controller would accept this")
	}
	text, err := update.Sign(m, priv)
	if err != nil {
		return err
	}
	fmt.Printf("version %s: signed\n", m.Version)
	return os.WriteFile(filepath.Join(dir, update.Name), text, 0o644)
}

func knows(pub ed25519.PublicKey) bool {
	for _, k := range update.Keys() {
		if k.Equal(pub) {
			return true
		}
	}
	return false
}

// notes returns the points below "## <version>" in the change log.
func notes(text, version string) (out []string) {
	on := false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if h, ok := strings.CutPrefix(l, "## "); ok {
			on = strings.Fields(h + " -")[0] == version
			continue
		}
		switch p, point := strings.CutPrefix(l, "- "); {
		case !on || l == "":
		case point:
			out = append(out, p)
		case len(out) > 0:
			out[len(out)-1] += " " + l // a long point goes on
		}
	}
	return out
}
