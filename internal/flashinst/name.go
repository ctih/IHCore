package flashinst

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The user's name for a backup is kept as typed in its description and is part of the
// folder's name, so that the folder can be told from the others on a computer too.

const maxBackupName = 40

// cleanName tidies up a name from the user.
func cleanName(s string) (string, error) {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r) || r == utf8.RuneError
	}), " ")
	if utf8.RuneCountInString(s) > maxBackupName {
		return "", fmt.Errorf("the name is too long, %d characters at most", maxBackupName)
	}
	return s, nil
}

var plainLetters = strings.NewReplacer("æ", "ae", "ø", "oe", "å", "aa", "Æ", "Ae", "Ø", "Oe", "Å", "Aa",
	"ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss", "é", "e", "É", "E")

// folder is the name of the backup's directory: the user's name in letters every
// system can read, then the time, which keeps two backups with one name apart.
func (m Manifest) folder() string {
	words := strings.FieldsFunc(plainLetters.Replace(m.Name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	when := m.Created.Format("20060102-150405")
	if len(words) == 0 {
		return when
	}
	return strings.Join(words, "-") + "_" + when
}

// save writes the description; the old one stays until the new one is complete.
func (m Manifest) save() error {
	m.ID = ""
	b, _ := json.MarshalIndent(m, "", "  ")
	f := filepath.Join(m.Dir, manifestName)
	if err := writeFileSync(f+".new", b); err != nil {
		return err
	}
	if err := os.Rename(f+".new", f); err != nil {
		return err
	}
	syncDir(m.Dir)
	return nil
}

// syncDir makes renames in dir survive a power cut, where the file system can.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// Rename gives a backup another name. The copies in it are not touched.
func (in *Installer) Rename(id, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("the name is empty")
	}
	if !in.hold(true) {
		return ErrBusy
	}
	defer in.hold(false)
	m, err := in.backup(id)
	if err != nil {
		return err
	}
	m.Name = name
	to := filepath.Join(filepath.Dir(m.Dir), m.folder())
	if to != m.Dir && exists(to) {
		return fmt.Errorf("the folder %s exists already", filepath.Base(to))
	}
	if err := m.save(); err != nil || to == m.Dir {
		return err
	}
	if err := os.Rename(m.Dir, to); err != nil {
		return err
	}
	syncDir(filepath.Dir(to))
	return nil
}
