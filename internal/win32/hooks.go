//go:build windows

package win32

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	wmMouseMove  = 0x0200
	wmLBtnDown   = 0x0201
	wmRBtnDown   = 0x0204
	wmQuit       = 0x0012

	llkhfInjected = 0x00000010
	llmhfInjected = 0x00000001

	vkEscape  = 0x1B
	vkPause   = 0x13
	vkF9      = 0x78
	vkM       = 0x4D
	vkP       = 0x50
	vkShift   = 0x10
	vkControl = 0x11
)

var (
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procPostThreadMessageW  = modUser32.NewProc("PostThreadMessageW")
	procGetAsyncKeyState    = modUser32.NewProc("GetAsyncKeyState")
	procGetCurrentThreadID  = modKernel32.NewProc("GetCurrentThreadId")
)

type kbdLLHookStruct struct {
	vkCode      uint32
	scanCode    uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

type msLLHookStruct struct {
	pt          Point
	mouseData   uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

type winMsg struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       Point
	lPrivate uint32
}

// Compile-time ABI size assertions for 64-bit Windows.
var (
	_ [24 - unsafe.Sizeof(kbdLLHookStruct{})]byte
	_ [unsafe.Sizeof(kbdLLHookStruct{}) - 24]byte
	_ [32 - unsafe.Sizeof(msLLHookStruct{})]byte
	_ [unsafe.Sizeof(msLLHookStruct{}) - 32]byte
	_ [48 - unsafe.Sizeof(winMsg{})]byte
	_ [unsafe.Sizeof(winMsg{}) - 48]byte
)

// HookEventType identifies global hotkey and user-takeover signals.
type HookEventType int

const (
	EventPTTDown HookEventType = iota + 1
	EventPTTUp
	EventPanicStop
	EventToggleDryRun
	EventToggleMute
	EventUserTakeover
	// EventTogglePause: Ctrl+Shift+P — "Luno Pause": microphone
	// access off until physically reactivated (same hotkey / tray).
	EventTogglePause
)

// HookManager runs WH_KEYBOARD_LL and WH_MOUSE_LL on a single LockOSThread message pump.
// Callbacks stay sub-millisecond and emit to a non-blocking buffered channel so Windows
// never hits LowLevelHooksTimeout.
type HookManager struct {
	events        chan HookEventType
	takeoverDelta int32

	activePlan atomic.Bool
	pttHeld    atomic.Bool
	toggleHeld atomic.Bool
	muteHeld   atomic.Bool
	pauseHeld  atomic.Bool
	hasAnchor  atomic.Bool
	anchorX    atomic.Int32
	anchorY    atomic.Int32

	running  atomic.Bool
	threadID atomic.Uint32
	doneCh   chan struct{}
}

var (
	activeHookMu  sync.RWMutex
	activeHookMgr *HookManager
	kbdHookCB     = syscall.NewCallback(lowLevelKeyboardProc)
	mouseHookCB   = syscall.NewCallback(lowLevelMouseProc)
)

// NewHookManager creates a HookManager with user-takeover mouse movement sensitivity in pixels.
func NewHookManager(takeoverDelta int) *HookManager {
	if takeoverDelta < 8 {
		takeoverDelta = 22
	}
	return &HookManager{
		events:        make(chan HookEventType, 32),
		takeoverDelta: int32(takeoverDelta),
	}
}

// Events returns the non-blocking event channel.
func (h *HookManager) Events() <-chan HookEventType {
	return h.events
}

// SetPlanActive toggles user-takeover detection while a multi-step plan is executing.
func (h *HookManager) SetPlanActive(active bool) {
	if active {
		if pt, ok := CursorPos(); ok {
			h.anchorX.Store(pt.X)
			h.anchorY.Store(pt.Y)
			h.hasAnchor.Store(true)
		}
		h.activePlan.Store(true)
	} else {
		h.activePlan.Store(false)
		h.hasAnchor.Store(false)
	}
}

// Start installs both low-level hooks on a dedicated OS thread with a Win32 message loop.
func (h *HookManager) Start() error {
	if h.running.Swap(true) {
		return nil
	}
	h.doneCh = make(chan struct{})
	readyCh := make(chan error, 1)

	activeHookMu.Lock()
	activeHookMgr = h
	activeHookMu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(h.doneCh)

		tid, _, _ := procGetCurrentThreadID.Call()
		h.threadID.Store(uint32(tid))

		hKbd, _, err := procSetWindowsHookExW.Call(whKeyboardLL, kbdHookCB, 0, 0)
		if hKbd == 0 {
			readyCh <- fmt.Errorf("SetWindowsHookExW(WH_KEYBOARD_LL) failed: %w", err)
			return
		}
		defer procUnhookWindowsHookEx.Call(hKbd)

		hMouse, _, err := procSetWindowsHookExW.Call(whMouseLL, mouseHookCB, 0, 0)
		if hMouse == 0 {
			readyCh <- fmt.Errorf("SetWindowsHookExW(WH_MOUSE_LL) failed: %w", err)
			return
		}
		defer procUnhookWindowsHookEx.Call(hMouse)

		readyCh <- nil

		var msg winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
		}
	}()

	if err := <-readyCh; err != nil {
		h.running.Store(false)
		return err
	}
	return nil
}

// Stop posts WM_QUIT to the hook thread and waits for clean unhooking.
func (h *HookManager) Stop() {
	if !h.running.Swap(false) {
		return
	}
	if tid := h.threadID.Load(); tid != 0 {
		_, _, _ = procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	}
	<-h.doneCh
	activeHookMu.Lock()
	if activeHookMgr == h {
		activeHookMgr = nil
	}
	activeHookMu.Unlock()
}

func (h *HookManager) emit(ev HookEventType) {
	select {
	case h.events <- ev:
	default:
	}
}

func isKeyDown(vk uintptr) bool {
	s, _, _ := procGetAsyncKeyState.Call(vk)
	return (s & 0x8000) != 0
}

func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode < 0 || lParam == 0 {
		r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return r
	}
	activeHookMu.RLock()
	mgr := activeHookMgr
	activeHookMu.RUnlock()
	if mgr == nil {
		r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return r
	}

	info := (*kbdLLHookStruct)(unsafe.Add(nil, lParam))
	if info.flags&llkhfInjected != 0 {
		r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return r
	}

	isDown := wParam == wmKeyDown || wParam == wmSysKeyDown
	isUp := wParam == wmKeyUp || wParam == wmSysKeyUp

	// F9 = Push-to-Talk (swallowed so F9 does not trigger Excel/IDE actions).
	// Ctrl+Shift+F9 = Toggle Dry-Run / Live (deduplicated against key auto-repeat).
	if info.vkCode == vkF9 {
		ctrl := isKeyDown(vkControl)
		shift := isKeyDown(vkShift)
		if isUp {
			mgr.toggleHeld.Store(false)
			if mgr.pttHeld.Swap(false) {
				mgr.emit(EventPTTUp)
			}
			return 1
		}
		if ctrl && shift {
			if isDown && !mgr.toggleHeld.Swap(true) {
				mgr.emit(EventToggleDryRun)
			}
			return 1
		}
		if isDown {
			if !mgr.pttHeld.Swap(true) {
				mgr.emit(EventPTTDown)
			}
		}
		return 1 // Swallow F9
	}

	// Ctrl+Shift+M = Instant Mute / Unmute microphone (privacy toggle when family/others are in the room).
	if info.vkCode == vkM {
		ctrl := isKeyDown(vkControl)
		shift := isKeyDown(vkShift)
		if isUp {
			if mgr.muteHeld.Swap(false) {
				return 1
			}
		} else if isDown && ctrl && shift {
			if !mgr.muteHeld.Swap(true) {
				mgr.emit(EventToggleMute)
			}
			return 1
		}
	}

	// Ctrl+Shift+P = "Luno Pause" toggle: microphone access off/on.
	// Reuses the mute dedup flag pattern (separate key, same shape).
	if info.vkCode == vkP {
		ctrl := isKeyDown(vkControl)
		shift := isKeyDown(vkShift)
		if isUp {
			mgr.pauseHeld.Store(false)
		} else if isDown && ctrl && shift {
			if !mgr.pauseHeld.Swap(true) {
				mgr.emit(EventTogglePause)
			}
			return 1
		}
	}

	// Pause key = immediate Panic Stop (also Esc while a plan is running).
	if isDown && info.vkCode == vkPause {
		mgr.emit(EventPanicStop)
		return 1
	}
	if isDown && info.vkCode == vkEscape && mgr.activePlan.Load() {
		mgr.activePlan.Store(false)
		mgr.emit(EventPanicStop)
		// Let Escape pass through normally as well.
	}

	r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return r
}

func lowLevelMouseProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		activeHookMu.RLock()
		mgr := activeHookMgr
		activeHookMu.RUnlock()
		if mgr != nil && mgr.activePlan.Load() {
			info := (*msLLHookStruct)(unsafe.Add(nil, lParam))
			if info.flags&llmhfInjected == 0 {
				if wParam == wmLBtnDown || wParam == wmRBtnDown {
					mgr.activePlan.Store(false)
					mgr.emit(EventUserTakeover)
				} else if wParam == wmMouseMove && mgr.hasAnchor.Load() {
					dx := info.pt.X - mgr.anchorX.Load()
					dy := info.pt.Y - mgr.anchorY.Load()
					if dx < 0 {
						dx = -dx
					}
					if dy < 0 {
						dy = -dy
					}
					if dx >= mgr.takeoverDelta || dy >= mgr.takeoverDelta {
						mgr.activePlan.Store(false)
						mgr.emit(EventUserTakeover)
					}
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return r
}
