//go:build windows

package win32

import (
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	monitorDefaultToNearest              = 2
	mdtEffectiveDPI                      = 0
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modShcore   = windows.NewLazySystemDLL("shcore.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procGetSystemMetrics              = modUser32.NewProc("GetSystemMetrics")
	procGetCursorPos                  = modUser32.NewProc("GetCursorPos")
	procMonitorFromPoint              = modUser32.NewProc("MonitorFromPoint")
	procMonitorFromWindow             = modUser32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW               = modUser32.NewProc("GetMonitorInfoW")
	procGetDpiForMonitor              = modShcore.NewProc("GetDpiForMonitor")
)

// Rect represents physical screen coordinates in pixels.
type Rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// Width returns the rectangle width in pixels.
func (r Rect) Width() int { return int(r.Right - r.Left) }

// Height returns the rectangle height in pixels.
func (r Rect) Height() int { return int(r.Bottom - r.Top) }

// Contains reports whether (x, y) is inside the rectangle.
func (r Rect) Contains(x, y int) bool {
	return x >= int(r.Left) && x < int(r.Right) && y >= int(r.Top) && y < int(r.Bottom)
}

// Point represents a 2D physical screen coordinate.
type Point struct {
	X int32
	Y int32
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor Rect
	rcWork    Rect
	dwFlags   uint32
}

// EnablePerMonitorDPIV2 switches the process to Per-Monitor DPI Awareness v2 so all
// Win32 coordinates (capture, cursor, SendInput, overlays) operate in true physical pixels.
func EnablePerMonitorDPIV2() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)
	}
}

// VirtualDesktopBounds returns the bounding rectangle across all active monitors,
// including negative Left/Top origins when a secondary display sits left/above primary.
func VirtualDesktopBounds() Rect {
	x, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	y, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	left := int32(x)
	top := int32(y)
	return Rect{
		Left:   left,
		Top:    top,
		Right:  left + int32(w),
		Bottom: top + int32(h),
	}
}

// CursorPos returns the current physical cursor position.
func CursorPos() (Point, bool) {
	var pt Point
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt, r != 0
}

// ActiveMonitorBounds returns the monitor bounds and effective DPI of the monitor containing
// the foreground window (or the cursor if no foreground window is available).
func ActiveMonitorBounds() (Rect, uint32) {
	var hMon uintptr
	if fg, _, _ := procGetForegroundWindow.Call(); fg != 0 {
		hMon, _, _ = procMonitorFromWindow.Call(fg, monitorDefaultToNearest)
	}
	if hMon == 0 {
		pt, _ := CursorPos()
		// Pack POINT (x int32, y int32) into a single 64-bit register on windows/amd64.
		packed := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
		hMon, _, _ = procMonitorFromPoint.Call(packed, monitorDefaultToNearest)
	}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if hMon != 0 {
		if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			dpi := uint32(96)
			if procGetDpiForMonitor.Find() == nil {
				var dx, dy uint32
				hr, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
				if hr == 0 && dx >= 72 && dx <= 480 {
					dpi = dx
				}
			}
			return mi.rcMonitor, dpi
		}
	}
	return VirtualDesktopBounds(), 96
}

// ToVirtualDesktopNormalized converts a physical screen coordinate (x, y) into the
// [0..65535] coordinate space required by SendInput with MOUSEEVENTF_ABSOLUTE|MOUSEEVENTF_VIRTUALDESK.
func ToVirtualDesktopNormalized(x, y int, vdesk Rect) (int32, int32) {
	vw := vdesk.Width()
	vh := vdesk.Height()
	if vw <= 1 {
		vw = 1920
	}
	if vh <= 1 {
		vh = 1080
	}
	// Clamp to virtual desktop bounds to prevent wrap-around.
	if x < int(vdesk.Left) {
		x = int(vdesk.Left)
	} else if x >= int(vdesk.Right) {
		x = int(vdesk.Right) - 1
	}
	if y < int(vdesk.Top) {
		y = int(vdesk.Top)
	} else if y >= int(vdesk.Bottom) {
		y = int(vdesk.Bottom) - 1
	}

	nx := int32(math.Round(float64(x-int(vdesk.Left)) * 65535.0 / float64(vw-1)))
	ny := int32(math.Round(float64(y-int(vdesk.Top)) * 65535.0 / float64(vh-1)))
	if nx < 0 {
		nx = 0
	} else if nx > 65535 {
		nx = 65535
	}
	if ny < 0 {
		ny = 0
	} else if ny > 65535 {
		ny = 65535
	}
	return nx, ny
}
