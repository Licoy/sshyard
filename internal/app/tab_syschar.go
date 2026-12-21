package app

// MyGo queues a window Shortcut for the next frame, but reports its key
// as untaken to Windows. The surface then sends the resulting WM_SYSCHAR
// to the menu, which sounds an alert. Leave the key to MyGo (including
// its modal and focus rules) and take just that character, once.
type tabSysChar struct {
	// The last frame's Alt+digit tab bindings for this workspace window.
	digits  [10]bool
	pending uintptr
}

const (
	wmKillFocus  = 0x0008
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	wmSysChar    = 0x0106
	altContext   = 1 << 29
	// Scan code, extended flag and Alt context survive translation even
	// on layouts where pressing the digit key types a symbol.
	keyOrigin = 0x1ff<<16 | altContext
)

type tabKeyMessage struct {
	msg, wp, lp uintptr
}

// MyGo maps the keypad's digits to the same keys as the top row. Alt
// codes that produce ordinary WM_CHAR input never go through this filter.
func (s *tabSysChar) bound(vk uintptr) bool {
	const vkNumpad0 = 0x60
	switch {
	case vk >= '0' && vk <= '9':
		return s.digits[vk-'0']
	case vk >= vkNumpad0 && vk <= vkNumpad0+9:
		return s.digits[vk-vkNumpad0]
	}
	return false
}

const vkShift, vkControl, vkMenu, vkLWin, vkRWin = 0x10, 0x11, 0x12, 0x5B, 0x5C

func altOnly(down func(uintptr) bool) bool {
	return down(vkMenu) && !down(vkShift) && !down(vkControl) && !down(vkLWin) && !down(vkRWin)
}

func (s *tabSysChar) take(m tabKeyMessage, down func(uintptr) bool) bool {
	switch m.msg {
	case wmSysKeyDown:
		s.pending = 0
		if m.lp&altContext != 0 && s.bound(m.wp) && altOnly(down) {
			s.pending = m.lp & keyOrigin
		}
	case wmSysChar:
		key := s.pending
		s.pending = 0
		return key != 0 && key == m.lp&keyOrigin && m.wp > ' '
	case wmKillFocus, wmKeyDown, wmKeyUp, wmSysKeyUp:
		s.pending = 0
	}
	return false
}

// WatchTabKeys installs the main workspace's tab key handler.
func (a *App) WatchTabKeys(hwnd uintptr) { a.main.tabKeys.watch(hwnd) }
