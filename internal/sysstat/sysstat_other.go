//go:build !linux

package sysstat

// Sample returns zeroed metrics off the controller so host builds compile.
func (s *Sampler) Sample() Metrics { return Metrics{} }
