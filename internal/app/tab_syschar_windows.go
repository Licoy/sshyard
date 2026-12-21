package app

import (
	"log"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	tabUser32         = windows.NewLazySystemDLL("user32.dll")
	tabFindWindow     = tabUser32.NewProc("FindWindowExW")
	tabGetKeyState    = tabUser32.NewProc("GetKeyState")
	tabComctl32       = windows.NewLazySystemDLL("comctl32.dll")
	tabSetSubclass    = tabComctl32.NewProc("SetWindowSubclass")
	tabRemoveSubclass = tabComctl32.NewProc("RemoveWindowSubclass")
	tabDefSubclass    = tabComctl32.NewProc("DefSubclassProc")

	// Workspace surfaces only, accessed on the main thread.
	tabSurfaces = map[uintptr]*tabSysChar{}
	tabProc     uintptr
)

// watch attaches to the workspace's native input surface on the
// main thread. The surface handles WM_SYSCHAR itself before the parent
// window sees the menu command.
func (s *tabSysChar) watch(parent uintptr) {
	if parent == 0 {
		log.Print("sshyard: missing workspace window handle for tab keys")
		return
	}
	class, err := windows.UTF16PtrFromString("MyGoSurface")
	if err != nil {
		panic(err) // constant class name
	}
	hwnd, _, err := tabFindWindow.Call(parent, 0, uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		log.Printf("sshyard: cannot find workspace input surface for tab keys: %v", err)
		return
	}
	if tabProc == 0 {
		tabProc = windows.NewCallback(tabKeyProc)
	}
	if ok, _, err := tabSetSubclass.Call(hwnd, tabProc, 1, 0); ok == 0 {
		log.Printf("sshyard: cannot watch workspace tab keys: %v", err)
		return
	}
	tabSurfaces[hwnd] = s
}

// The six arguments are the Win32 SUBCLASSPROC signature.
func tabKeyProc(hwnd, msg, wp, lp, id, _ uintptr) uintptr {
	const wmNCDestroy = 0x0082
	if msg == wmNCDestroy {
		delete(tabSurfaces, hwnd)
		if ok, _, err := tabRemoveSubclass.Call(hwnd, tabProc, id); ok == 0 {
			log.Printf("sshyard: cannot remove workspace tab key handler: %v", err)
		}
	} else if s := tabSurfaces[hwnd]; s != nil {
		if s.take(tabKeyMessage{msg, wp, lp}, tabKeyDown) {
			return 0
		}
	}
	result, _, _ := tabDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func tabKeyDown(vk uintptr) bool {
	r, _, _ := tabGetKeyState.Call(vk)
	return r&0x8000 != 0
}
