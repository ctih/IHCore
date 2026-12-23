//go:build !linux

package projsrc

// Box finds nothing on other systems.
func Box() *Finder { return &Finder{} }
