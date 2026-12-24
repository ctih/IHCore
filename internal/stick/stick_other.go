//go:build !linux

package stick

import "errors"

// Read and Grow exist only on the controller.
func Read(string) Info { return Info{} }

func Grow(string) (Info, error) { return Info{}, errors.New("not on this system") }
