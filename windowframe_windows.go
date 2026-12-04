//go:build windows

package main

import (
	"sync"

	"golang.org/x/sys/windows"
)

var windowsBefore11 = sync.OnceValue(func() bool {
	v := windows.RtlGetVersion()
	return framelessForWindowsVersion(v.MajorVersion, v.BuildNumber)
})

// windowFrameless reports whether workspace windows should be frameless on
// this version of Windows. RtlGetVersion matches MyGo's own Windows 11 check
// regardless of executable manifest settings.
func windowFrameless() bool { return windowsBefore11() }
