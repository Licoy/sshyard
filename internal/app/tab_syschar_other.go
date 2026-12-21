//go:build !windows

package app

// watch is needed only for Windows menu mnemonics.
func (*tabSysChar) watch(uintptr) {}
