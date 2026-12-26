package flashinst

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

// State is what the web page shows.
type State struct {
	Version    string `json:"version"`
	Ready      bool   `json:"ready"` // started from the stick, partitions known
	BootedFrom string `json:"booted_from"`
	Installed  bool   `json:"installed"`
	// Java lists the places for the stock Java files, first the one it can run from.
	Java []JavaPlace `json:"java"`
	// JavaInFlash: the files can be fetched from the original system.
	JavaInFlash bool       `json:"java_in_flash"`
	SDCard      bool       `json:"sd_card"`
	Stick       string     `json:"stick"`      // "start", "spare" or "": what the USB stick does
	PullStick   bool       `json:"pull_stick"` // it must be out for the internal flash to start
	Targets     []Target   `json:"targets"`
	Backups     []Manifest `json:"backups"`
	Job         *Job       `json:"job,omitempty"`
}

// State reads the current situation.
func (in *Installer) State() State {
	s := State{Version: in.Version, BootedFrom: in.Sys.BootedFrom(), Job: in.Job(), Targets: []Target{}, Backups: []Manifest{}}
	if env, err := in.Sys.EnvGet(); err == nil {
		s.Installed = env["ihc_flash"] == "1"
	}
	s.SDCard, s.Stick = in.Sys.SDCard() != "", in.stickRole()
	s.PullStick = in.pullStick(s.Stick, s.Installed)
	if s.BootedFrom != "" {
		s.Java = in.javaPlaces()
	}
	if s.BootedFrom != "usb" {
		return s
	}
	s.JavaInFlash = !s.Installed
	if d, err := in.Sys.Open(partData, false); err == nil {
		d.Close()
		s.Ready = true
	}
	s.Targets = append(s.Targets, in.Sys.Targets()...)
	s.Backups = append(s.Backups, in.Backups()...)
	return s
}

// Request is one command from the web page or the command line.
type Request struct {
	Action string `json:"action"` // backup, rename, java, check, install, restore, stick, restart, cancel
	Target string `json:"target"` // backup, java: where to; stick: "start" or "spare"
	Move   bool   `json:"move"`   // java: remove the other copies
	Backup string `json:"backup"` // rename, check, install, restore: which one
	Name   string `json:"name"`   // backup, rename: the user's name for it
	Java   bool   `json:"java"`   // check, install: include stock Java
	// check, install: drivers to copy to the internal flash
	Drivers []string `json:"drivers"`
	// Erase must repeat the backup's id for the actions that overwrite the
	// flash, so that no stray request can start them.
	Erase string `json:"erase"`
}

// Do starts what the request asks for.
func (in *Installer) Do(r Request) error {
	if (r.Action == "install" || r.Action == "restore") && (r.Erase == "" || r.Erase != r.Backup) {
		return fmt.Errorf("%s overwrites the internal flash and was not confirmed", r.Action)
	}
	switch r.Action {
	case "backup":
		return in.Backup(r.Target, r.Name)
	case "rename":
		return in.Rename(r.Backup, r.Name)
	case "java":
		return in.SaveJava(r.Target, r.Move)
	case "check":
		return in.Install(r.Backup, r.Java, r.Drivers, true)
	case "install":
		return in.Install(r.Backup, r.Java, r.Drivers, false)
	case "restore":
		return in.Restore(r.Backup)
	case "stick":
		return in.SetStick(r.Target)
	case "restart":
		return in.RestartFlash()
	case "cancel":
		return in.Cancel()
	}
	return fmt.Errorf("unknown action %q", r.Action)
}

const usage = `ihcflash status
ihcflash backup <sd|usb> ["name=NAME"]
ihcflash rename <backup> "name=NAME"
ihcflash java    [sd|usb|nand] [move]        save the stock Java files there
ihcflash check   <backup> [java] [driver=NAME ...]           dry run, writes nothing
ihcflash install <backup> [java] [driver=NAME ...] --erase   overwrites the internal flash
ihcflash restore <backup> [partition] --erase
ihcflash stick   <start|spare>              what the USB stick is for
`

// CLI runs one command and prints the progress. It returns the exit code.
func (in *Installer) CLI(args []string, out io.Writer) int {
	var words []string
	erase := false
	for _, a := range args {
		if a == "--erase" {
			erase = true
		} else {
			words = append(words, a)
		}
	}
	arg := func(i int) string {
		if i < len(words) {
			return words[i]
		}
		return ""
	}
	if arg(0) == "status" {
		s := in.State()
		fmt.Fprintf(out, "ready %v, started from %q, installed %v, sd card %v, stick %q\n", s.Ready, s.BootedFrom, s.Installed, s.SDCard, s.Stick)
		for _, p := range s.Java {
			fmt.Fprintf(out, "java %s: %s, saved %v, runs %v, %d MB free\n", p.ID, p.Path, p.Saved, p.Runs, p.Free>>20)
		}
		for _, t := range s.Targets {
			fmt.Fprintf(out, "target %s: %s, %d MB free\n", t.ID, t.Name, t.Free>>20)
		}
		for _, b := range s.Backups {
			fmt.Fprintf(out, "backup %s: %q %s, %d partitions, installed=%v\n", b.ID, b.Name, b.Created.Format(time.RFC3339), len(b.Parts), b.Installed)
			for _, p := range b.Parts {
				fmt.Fprintf(out, "  %-17s %9d bytes  bad %v unreadable %v repaired %d  %s\n", p.Name, p.Bytes, p.Bad, p.Unreadable, p.Corrected, p.SHA256[:16])
			}
		}
		return 0
	}
	req := Request{Action: arg(0), Target: arg(1), Backup: arg(1), Java: slices.Contains(words, "java"), Move: slices.Contains(words, "move")}
	for _, w := range words {
		if d, ok := strings.CutPrefix(w, "driver="); ok {
			req.Drivers = append(req.Drivers, d)
		}
		if n, ok := strings.CutPrefix(w, "name="); ok {
			req.Name = n
		}
	}
	if erase {
		req.Erase = req.Backup
	}
	var err error
	switch {
	case arg(0) == "" || arg(0) == "cancel":
		fmt.Fprint(out, usage)
		return 2
	case arg(0) == "restore" && arg(2) != "" && erase:
		err = in.RestorePart(arg(1), arg(2))
	default:
		err = in.Do(req)
	}
	if err == nil && req.Action != "stick" && req.Action != "rename" {
		err = in.follow(out)
	}
	if err != nil {
		fmt.Fprintln(out, "FAILED:", err)
		return 1
	}
	fmt.Fprintln(out, "done")
	return 0
}

// follow prints each step as it ends.
func (in *Installer) follow(out io.Writer) error {
	shown, start := 0, time.Now()
	for {
		j := in.Job()
		for shown < len(j.Steps) && (j.Steps[shown].State == "done" || j.Steps[shown].State == "failed") {
			s := j.Steps[shown]
			fmt.Fprintf(out, "%5.0fs %-6s %s  %s\n", time.Since(start).Seconds(), s.State, s.Name, s.Detail)
			shown++
		}
		if j.State != "running" {
			return in.Wait()
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Main is the command-line program (the daemon's binary, started as ihcflash).
func Main(data, version string) {
	in := &Installer{Sys: BoxSys(), Data: data, Version: version}
	os.Exit(in.CLI(os.Args[1:], os.Stdout))
}

// String names a job for logs and messages.
func (r Request) String() string {
	return strings.TrimSpace(r.Action + " " + r.Target + r.Backup)
}
