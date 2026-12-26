package flashinst

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupFolder(t *testing.T) {
	when := time.Date(2026, 12, 26, 9, 30, 5, 0, time.UTC)
	for name, want := range map[string]string{
		"":                                 "20261226-093005",
		"Original firmware":                "Original-firmware_20261226-093005",
		"  a \t b\n":                       "a-b_20261226-093005",
		"Før ændring, blå":                 "Foer-aendring-blaa_20261226-093005",
		"../../etc/x":                      "etc-x_20261226-093005",
		`C:\*?[a]"<>|`:                     "C-a_20261226-093005",
		"家":                                "20261226-093005",
		"\x00\xff.":                        "20261226-093005",
		"con":                              "con_20261226-093005",
		strings.Repeat("ø", maxBackupName): strings.Repeat("oe", maxBackupName) + "_20261226-093005",
	} {
		c, err := cleanName(name)
		if err != nil {
			t.Errorf("%q: %v", name, err)
		}
		if got := (Manifest{Name: c, Created: when}).folder(); got != want {
			t.Errorf("%q: folder %q, want %q", name, got, want)
		}
	}
	if _, err := cleanName(strings.Repeat("ø", maxBackupName+1)); err == nil {
		t.Error("a name that is too long is accepted")
	}
}

func TestBackupNames(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	if err := b.do(b.in.Do(Request{Action: "backup", Target: "sd", Name: " Før  ændring "})); err != nil {
		t.Fatal(err)
	}
	one := b.in.Backups()[0]
	if one.Name != "Før ændring" || !strings.HasPrefix(one.ID, "sd/Foer-aendring_20") || filepath.Base(one.Dir) != one.folder() {
		t.Fatalf("name %q, id %q", one.Name, one.ID)
	}
	if j := b.in.Job(); !strings.Contains(j.Steps[len(j.Steps)-1].Detail, one.folder()) {
		t.Errorf("the last step does not name the folder: %+v", j.Steps[len(j.Steps)-1])
	}

	// a backup of an older version, without a name
	old := filepath.Join(b.sd, backupDir, one.Created.Format("20060102-150405"))
	if err := os.Rename(one.Dir, old); err != nil {
		t.Fatal(err)
	}
	one.Name, one.Dir = "", old
	if err := one.save(); err != nil {
		t.Fatal(err)
	}
	id := "sd/" + filepath.Base(old)
	rename := func(id, name string) error {
		return b.in.Do(Request{Action: "rename", Backup: id, Name: name})
	}
	if rename(id, " ") == nil || rename("sd/none", "x") == nil || rename("sd/..", "x") == nil || rename(id, strings.Repeat("x", 41)) == nil {
		t.Error("a wrong name or backup is accepted")
	}
	b.in.hold(true)
	if rename(id, "x") != ErrBusy {
		t.Error("renamed while something else runs")
	}
	b.in.hold(false)
	if err := rename(id, "Original firmware"); err != nil {
		t.Fatal(err)
	}
	l := b.in.Backups()
	if len(l) != 1 || l[0].Name != "Original firmware" || !strings.HasPrefix(l[0].ID, "sd/Original-firmware_") || exists(old) {
		t.Fatalf("after the change: %+v", l)
	}
	if err := rename(l[0].ID, "Original firmware!"); err != nil { // the same folder
		t.Error(err)
	}
	// a folder of that name is there already: nothing gets lost
	os.Mkdir(filepath.Join(b.sd, backupDir, Manifest{Name: "taken", Created: l[0].Created}.folder()), 0o755)
	if rename(l[0].ID, "taken") == nil {
		t.Error("the name of an existing folder is accepted")
	}
	if l = b.in.Backups(); len(l) != 1 || l[0].Name != "Original firmware!" {
		t.Fatalf("after the refusal: %+v", l)
	}
	// it is still complete: it can be put back
	if err := b.do(b.in.Restore(l[0].ID)); err != nil {
		t.Error(err)
	}
}
