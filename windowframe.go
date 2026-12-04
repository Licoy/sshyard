package main

import "github.com/egoist/mygo"

// windows11Build is the first Windows 11 build (22000). Earlier builds
// (Windows 10) draw a 1px visible DWM border line along the left, right and
// bottom of a hidden-title-bar window; MyGo's frameless window expands its
// client area over that pixel while keeping the invisible resize borders, top
// resize edge and drop shadow.
const windows11Build = 22000

// framelessForWindowsVersion reports whether workspace windows on Windows
// should use Frameless for the OS version reported by RtlGetVersion.
// Windows 10 (and earlier) returns true; Windows 11 (build 22000+) and future
// major versions return false so native rounded corners stay intact.
func framelessForWindowsVersion(major, build uint32) bool {
	return major > 0 && (major < 10 || (major == 10 && build < windows11Build))
}

// applyWorkspaceChrome configures the shared frame chrome for workspace
// windows (the main window and secondary workspace windows).
func applyWorkspaceChrome(opts *mygo.WindowOptions, frameless bool) {
	if frameless {
		// Windows 10: MyGo only covers the 1px visible DWM border on frameless
		// windows; the view still draws the title bar and window controls.
		opts.Frameless = true
	} else {
		// One unified toolbar: the page draws the title area, the window
		// controls sit over it, inset on macOS. On Linux and Windows 11 the
		// title bar draws the window's buttons in the app's look.
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TitleBarHeight = 40
		opts.TrafficLightPosition = &mygo.Point{X: 14, Y: 13}
		opts.HideWindowButtons = ownWindowButtons()
	}
	// The sidebar's glass: the system's material on macOS, where the sidebar
	// leaves its fill clear; a solid fill elsewhere.
	opts.Vibrancy = windowVibrancy()
}
