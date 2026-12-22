//go:build !linux

package flashinst

import "io/fs"

type owner struct{ uid, gid int }

func ownerOf(fs.FileInfo) owner        { return owner{} }
func chown(string, owner) error        { return nil }
func sameDevice(_, _ fs.FileInfo) bool { return true }
func syncAll()                         {}

// BoxSys exists only on the controller.
func BoxSys() Sys { return Sys{} }
