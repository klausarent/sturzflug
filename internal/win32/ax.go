//go:build windows

package win32

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	gwlStyle         = ^uintptr(15) // -16
	esPasswordStyle  = 0x0020
	maxChildControls = 128
)

var (
	procEnumChildWindows = modUser32.NewProc("EnumChildWindows")
	procGetClassNameW    = modUser32.NewProc("GetClassNameW")
	procGetWindowLongW   = modUser32.NewProc("GetWindowLongW")
	procGetWindowRect    = modUser32.NewProc("GetWindowRect")
	procIsWindowEnabled  = modUser32.NewProc("IsWindowEnabled")
)

// WindowIdentity describes the currently focused foreground window.
type WindowIdentity struct {
	HWND              uintptr
	PID               uint32
	Title             string
	ProcessName       string
	ClassName         string
	HasPasswordFields bool
}

// ControlElement describes a visible child Win32 control for fast offline grounding (< 5 ms).
type ControlElement struct {
	HWND      uintptr
	ClassName string
	Name      string
	Bounds    Rect
	Sensitive bool
}

// Center returns the physical center point of the control.
func (c ControlElement) Center() (int, int) {
	return int(c.Bounds.Left+c.Bounds.Right) / 2, int(c.Bounds.Top+c.Bounds.Bottom) / 2
}

var (
	childEnumMu   sync.Mutex
	childEnumList []ControlElement
	childEnumCB   = syscall.NewCallback(enumChildProc)
)

func enumChildProc(hwnd uintptr, _ uintptr) uintptr {
	if len(childEnumList) >= maxChildControls {
		return 0
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	en, _, _ := procIsWindowEnabled.Call(hwnd)
	if en == 0 {
		return 1
	}
	var rc Rect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if ok == 0 || rc.Width() < 6 || rc.Height() < 6 {
		return 1
	}
	cls := windowClassName(hwnd)
	style, _, _ := procGetWindowLongW.Call(hwnd, gwlStyle)
	sensitive := strings.EqualFold(cls, "Edit") && (style&esPasswordStyle != 0)
	name := ""
	if !sensitive {
		name = windowText(hwnd)
	}
	childEnumList = append(childEnumList, ControlElement{
		HWND:      hwnd,
		ClassName: cls,
		Name:      name,
		Bounds:    rc,
		Sensitive: sensitive,
	})
	return 1
}

// ForegroundSnapshot returns identity + visible Win32 child controls of the foreground window.
// Password fields (ES_PASSWORD) are flagged as Sensitive and their text is never read.
func ForegroundSnapshot() (WindowIdentity, []ControlElement) {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return WindowIdentity{}, nil
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&pid)))
	id := WindowIdentity{
		HWND:        fg,
		PID:         pid,
		Title:       windowText(fg),
		ProcessName: ProcessBaseName(pid),
		ClassName:   windowClassName(fg),
	}

	childEnumMu.Lock()
	childEnumList = childEnumList[:0]
	_, _, _ = procEnumChildWindows.Call(fg, childEnumCB, 0)
	out := make([]ControlElement, len(childEnumList))
	copy(out, childEnumList)
	childEnumMu.Unlock()

	for _, el := range out {
		if el.Sensitive {
			id.HasPasswordFields = true
			break
		}
	}
	return id, out
}

func windowClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
