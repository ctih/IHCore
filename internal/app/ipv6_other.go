//go:build !linux

package app

func (a *App) enableIPv6() error { return nil }
