//go:build windows && amd64

package win32

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	coinitMultithreaded   = 0x0
	clsctxInprocServer    = 0x1
	treeScopeDescendants  = 4
	automationModeNone    = 0
	vtI4                  = 3
	maxUIACandidates      = 128
	maxUIAPasswordScan    = 512

	uiaBoundingRectPropID        = 30001
	uiaControlTypePropID         = 30003
	uiaNamePropID                = 30005
	uiaHasKeyboardFocusPropID    = 30008
	uiaIsKeyboardFocusablePropID = 30009
	uiaIsEnabledPropID           = 30010
	uiaAutomationIDPropID        = 30011
	uiaIsPasswordPropID          = 30019
	uiaIsOffscreenPropID         = 30022

	UIAControlButton    = 50000
	UIAControlComboBox  = 50003
	UIAControlEdit      = 50004
	UIAControlHyperlink = 50005
	UIAControlMenuItem  = 50011
	UIAControlTabItem   = 50019
)

var (
	modOle32    = windows.NewLazySystemDLL("ole32.dll")
	modOleAut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procSysFreeString    = modOleAut32.NewProc("SysFreeString")
	procSysStringLen     = modOleAut32.NewProc("SysStringLen")

	clsidCUIAutomation = windows.GUID{
		Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201,
		Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e},
	}
	iidIUIAutomation = windows.GUID{
		Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a,
		Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee},
	}
)

// variant64 matches the 24-byte Windows x64 VARIANT layout (passed by pointer on amd64).
type variant64 struct {
	vt   uint16
	res1 uint16
	res2 uint16
	res3 uint16
	val  int64
	pad  int64
}

var (
	_ [24 - unsafe.Sizeof(variant64{})]byte
	_ [unsafe.Sizeof(variant64{}) - 24]byte
)

// UIAElement describes a visible, interactive Windows UI Automation control.
type UIAElement struct {
	Name              string
	AutomationID      string
	ControlType       int32
	Bounds            Rect
	HasKeyboardFocus  bool
	KeyboardFocusable bool
	IsPassword        bool
}

// Center returns the physical center point of the UIA element.
func (e UIAElement) Center() (int, int) {
	return int(e.Bounds.Left+e.Bounds.Right) / 2, int(e.Bounds.Top+e.Bounds.Bottom) / 2
}

// UIASnapshot holds cached interactive candidates + password flag + latency for a window.
type UIASnapshot struct {
	Elements    []UIAElement
	HasPassword bool
	Truncated   bool
	LatencyMs   float64
}

// FocusedUIA describes the currently keyboard-focused UIA control (< 5 ms query).
type FocusedUIA struct {
	Found       bool
	ControlType int32
	Name        string
	IsPassword  bool
}

type uiaReq struct {
	kind     int // 1 = snapshot window, 2 = focused element
	hwnd     uintptr
	deadline time.Time
	respCh   chan any
}

// UIAClient runs Windows UI Automation COM calls on one dedicated MTA thread with pre-built
// CacheRequest and Condition objects for ~40-65 ms candidate queries (zero CGo).
type UIAClient struct {
	once   sync.Once
	initCh chan error
	reqs   chan uiaReq
	closed chan struct{}
}

var (
	defaultUIAMu sync.Mutex
	defaultUIA   *UIAClient
)

// DefaultUIA returns the process-wide lazy-initialized UI Automation worker.
func DefaultUIA() *UIAClient {
	defaultUIAMu.Lock()
	defer defaultUIAMu.Unlock()
	if defaultUIA == nil {
		defaultUIA = NewUIAClient()
	}
	return defaultUIA
}

// NewUIAClient starts a dedicated MTA COM worker for UI Automation queries.
func NewUIAClient() *UIAClient {
	c := &UIAClient{
		initCh: make(chan error, 1),
		reqs:   make(chan uiaReq, 8),
		closed: make(chan struct{}),
	}
	go c.workerLoop()
	return c
}

// SnapshotWindow queries visible interactive UIA controls (Edit, Button, Hyperlink, TabItem, MenuItem, ComboBox)
// inside hwnd with a strict timeout so a hung UI thread can never stall Sturzflug.
func (c *UIAClient) SnapshotWindow(ctx context.Context, hwnd uintptr, timeout time.Duration) (UIASnapshot, error) {
	if hwnd == 0 {
		return UIASnapshot{}, fmt.Errorf("invalid hwnd 0")
	}
	if timeout <= 0 {
		timeout = 260 * time.Millisecond
	}
	respCh := make(chan any, 1)
	req := uiaReq{kind: 1, hwnd: hwnd, deadline: time.Now().Add(timeout), respCh: respCh}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case c.reqs <- req:
	case <-ctx.Done():
		return UIASnapshot{}, ctx.Err()
	case <-timer.C:
		return UIASnapshot{}, fmt.Errorf("UIA worker busy (timeout)")
	}

	select {
	case res := <-respCh:
		switch v := res.(type) {
		case UIASnapshot:
			return v, nil
		case error:
			return UIASnapshot{}, v
		default:
			return UIASnapshot{}, fmt.Errorf("unexpected UIA response")
		}
	case <-ctx.Done():
		return UIASnapshot{}, ctx.Err()
	case <-timer.C:
		return UIASnapshot{}, fmt.Errorf("UIA SnapshotWindow timeout (%v)", timeout)
	}
}

// FocusedElement inspects the currently keyboard-focused UIA control (< 5 ms) for focus/password checks.
func (c *UIAClient) FocusedElement(ctx context.Context, timeout time.Duration) (FocusedUIA, error) {
	if timeout <= 0 {
		timeout = 120 * time.Millisecond
	}
	respCh := make(chan any, 1)
	req := uiaReq{kind: 2, deadline: time.Now().Add(timeout), respCh: respCh}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case c.reqs <- req:
	case <-ctx.Done():
		return FocusedUIA{}, ctx.Err()
	case <-timer.C:
		return FocusedUIA{}, fmt.Errorf("UIA worker busy")
	}

	select {
	case res := <-respCh:
		switch v := res.(type) {
		case FocusedUIA:
			return v, nil
		case error:
			return FocusedUIA{}, v
		default:
			return FocusedUIA{}, fmt.Errorf("unexpected UIA response")
		}
	case <-ctx.Done():
		return FocusedUIA{}, ctx.Err()
	case <-timer.C:
		return FocusedUIA{}, fmt.Errorf("UIA FocusedElement timeout")
	}
}

func (c *UIAClient) workerLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.closed)

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	comInit := hr == 0 || hr == 1 // S_OK or S_FALSE
	if comInit {
		defer procCoUninitialize.Call()
	}

	var uia uintptr
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)),
		uintptr(unsafe.Pointer(&uia)),
	)
	if hr != 0 || uia == 0 {
		err := fmt.Errorf("CoCreateInstance(CUIAutomation) failed: 0x%x", hr)
		c.initCh <- err
		for req := range c.reqs {
			req.respCh <- err
		}
		return
	}
	defer comRelease(uia)

	cacheReq, err := buildUIACacheRequest(uia)
	if err != nil {
		c.initCh <- err
		for req := range c.reqs {
			req.respCh <- err
		}
		return
	}
	defer comRelease(cacheReq)

	cond, err := buildInteractiveCondition(uia)
	if err != nil {
		c.initCh <- err
		for req := range c.reqs {
			req.respCh <- err
		}
		return
	}
	defer comRelease(cond)

	c.initCh <- nil

	for req := range c.reqs {
		if !req.deadline.IsZero() && time.Now().After(req.deadline) {
			req.respCh <- fmt.Errorf("UIA request expired before execution")
			continue
		}
		switch req.kind {
		case 1:
			snap, err := queryWindowUIA(uia, req.hwnd, cond, cacheReq)
			if err != nil {
				req.respCh <- err
			} else {
				req.respCh <- snap
			}
		case 2:
			foc, err := queryFocusedUIA(uia)
			if err != nil {
				req.respCh <- err
			} else {
				req.respCh <- foc
			}
		}
	}
}

func comVtbl(obj uintptr, slot uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Add(nil, obj))
	return *(*uintptr)(unsafe.Add(nil, vtbl+slot*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		_, _, _ = syscall.SyscallN(comVtbl(obj, 2), obj)
	}
}

func buildUIACacheRequest(uia uintptr) (uintptr, error) {
	var req uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(uia, 20), uia, uintptr(unsafe.Pointer(&req)))
	if hr != 0 || req == 0 {
		return 0, fmt.Errorf("CreateCacheRequest failed: 0x%x", hr)
	}
	props := []uintptr{
		uiaBoundingRectPropID,
		uiaControlTypePropID,
		uiaNamePropID,
		uiaHasKeyboardFocusPropID,
		uiaIsKeyboardFocusablePropID,
		uiaIsEnabledPropID,
		uiaAutomationIDPropID,
		uiaIsPasswordPropID,
		uiaIsOffscreenPropID,
	}
	for _, p := range props {
		if hr, _, _ := syscall.SyscallN(comVtbl(req, 3), req, p); hr != 0 {
			comRelease(req)
			return 0, fmt.Errorf("CacheRequest.AddProperty(%d) failed: 0x%x", p, hr)
		}
	}
	// AutomationElementMode_None (0): zero live COM proxies -> massive speedup!
	if hr, _, _ := syscall.SyscallN(comVtbl(req, 11), req, automationModeNone); hr != 0 {
		comRelease(req)
		return 0, fmt.Errorf("CacheRequest.put_AutomationElementMode failed: 0x%x", hr)
	}
	return req, nil
}

func createControlTypeCondition(uia uintptr, controlType int32) (uintptr, error) {
	v := variant64{vt: vtI4, val: int64(controlType)}
	var cond uintptr
	// On Windows amd64 ABI, 24-byte VARIANT is passed by pointer in r8.
	hr, _, _ := syscall.SyscallN(
		comVtbl(uia, 23), // CreatePropertyCondition
		uia,
		uiaControlTypePropID,
		uintptr(unsafe.Pointer(&v)),
		uintptr(unsafe.Pointer(&cond)),
	)
	if hr != 0 || cond == 0 {
		return 0, fmt.Errorf("CreatePropertyCondition(%d) failed: 0x%x", controlType, hr)
	}
	return cond, nil
}

func buildInteractiveCondition(uia uintptr) (uintptr, error) {
	types := []int32{
		UIAControlEdit,
		UIAControlButton,
		UIAControlHyperlink,
		UIAControlTabItem,
		UIAControlMenuItem,
		UIAControlComboBox,
	}
	var acc uintptr
	for _, ct := range types {
		c, err := createControlTypeCondition(uia, ct)
		if err != nil {
			comRelease(acc)
			return 0, err
		}
		if acc == 0 {
			acc = c
			continue
		}
		var combined uintptr
		hr, _, _ := syscall.SyscallN(
			comVtbl(uia, 28), // CreateOrCondition
			uia, acc, c, uintptr(unsafe.Pointer(&combined)),
		)
		comRelease(acc)
		comRelease(c)
		if hr != 0 || combined == 0 {
			return 0, fmt.Errorf("CreateOrCondition failed: 0x%x", hr)
		}
		acc = combined
	}
	return acc, nil
}

func queryWindowUIA(uia, hwnd, cond, cacheReq uintptr) (UIASnapshot, error) {
	t0 := time.Now()
	var root uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(uia, 6), uia, hwnd, uintptr(unsafe.Pointer(&root))) // ElementFromHandle
	if hr != 0 || root == 0 {
		return UIASnapshot{}, fmt.Errorf("ElementFromHandle failed: 0x%x", hr)
	}
	defer comRelease(root)

	var arr uintptr
	hr, _, _ = syscall.SyscallN(
		comVtbl(root, 8), // FindAllBuildCache
		root,
		treeScopeDescendants,
		cond,
		cacheReq,
		uintptr(unsafe.Pointer(&arr)),
	)
	if hr != 0 || arr == 0 {
		return UIASnapshot{}, fmt.Errorf("FindAllBuildCache failed: 0x%x", hr)
	}
	defer comRelease(arr)

	var count int32
	if hr, _, _ := syscall.SyscallN(comVtbl(arr, 3), arr, uintptr(unsafe.Pointer(&count))); hr != 0 {
		return UIASnapshot{}, fmt.Errorf("ElementArray.get_Length failed: 0x%x", hr)
	}
	if count <= 0 {
		return UIASnapshot{LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0}, nil
	}

	scanLimit := int(count)
	truncated := false
	if scanLimit > maxUIAPasswordScan {
		scanLimit = maxUIAPasswordScan
		truncated = true
	}
	snap := UIASnapshot{
		Elements:  make([]UIAElement, 0, min(scanLimit, 64)),
		Truncated: truncated,
	}

	for i := 0; i < scanLimit; i++ {
		var el uintptr
		hr, _, _ := syscall.SyscallN(comVtbl(arr, 4), arr, uintptr(i), uintptr(unsafe.Pointer(&el))) // GetElement
		if hr != 0 || el == 0 {
			continue
		}

		var enabled, offscreen, isPwd, focusable, hasFocus, ctrlType int32
		var rc Rect
		hrPwd, _, _ := syscall.SyscallN(comVtbl(el, 67), el, uintptr(unsafe.Pointer(&isPwd)))
		hrOff, _, _ := syscall.SyscallN(comVtbl(el, 70), el, uintptr(unsafe.Pointer(&offscreen)))
		if hrPwd != 0 {
			// Fail-closed: unreadable password property -> skip element safely.
			comRelease(el)
			continue
		}
		if isPwd != 0 && (hrOff != 0 || offscreen == 0) {
			snap.HasPassword = true
			comRelease(el)
			continue // NEVER expose password control text or click coordinates
		}
		if len(snap.Elements) >= maxUIACandidates {
			snap.Truncated = true
			comRelease(el)
			continue // Keep scanning remaining items for HasPassword even after candidate cap!
		}
		hrEn, _, _ := syscall.SyscallN(comVtbl(el, 60), el, uintptr(unsafe.Pointer(&enabled)))
		hrRc, _, _ := syscall.SyscallN(comVtbl(el, 75), el, uintptr(unsafe.Pointer(&rc)))
		if hrEn != 0 || hrOff != 0 || hrRc != 0 || enabled == 0 || offscreen != 0 || rc.Width() < 8 || rc.Height() < 8 {
			comRelease(el)
			continue
		}
		_, _, _ = syscall.SyscallN(comVtbl(el, 59), el, uintptr(unsafe.Pointer(&focusable)))
		_, _, _ = syscall.SyscallN(comVtbl(el, 58), el, uintptr(unsafe.Pointer(&hasFocus)))
		_, _, _ = syscall.SyscallN(comVtbl(el, 53), el, uintptr(unsafe.Pointer(&ctrlType)))

		name := readAndFreeBSTR(el, 55)   // get_CachedName
		autoID := readAndFreeBSTR(el, 61) // get_CachedAutomationId
		comRelease(el)

		snap.Elements = append(snap.Elements, UIAElement{
			Name:              name,
			AutomationID:      autoID,
			ControlType:       ctrlType,
			Bounds:            rc,
			HasKeyboardFocus:  hasFocus != 0,
			KeyboardFocusable: focusable != 0,
		})
	}
	snap.LatencyMs = float64(time.Since(t0).Microseconds()) / 1000.0
	return snap, nil
}

func queryFocusedUIA(uia uintptr) (FocusedUIA, error) {
	var el uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(uia, 8), uia, uintptr(unsafe.Pointer(&el))) // GetFocusedElement
	if hr != 0 || el == 0 {
		return FocusedUIA{}, fmt.Errorf("GetFocusedElement failed: 0x%x", hr)
	}
	defer comRelease(el)

	var ctrlType, isPwd int32
	if hr, _, _ := syscall.SyscallN(comVtbl(el, 35), el, uintptr(unsafe.Pointer(&isPwd))); hr != 0 {
		return FocusedUIA{}, fmt.Errorf("get_CurrentIsPassword failed: 0x%x", hr)
	}
	_, _, _ = syscall.SyscallN(comVtbl(el, 21), el, uintptr(unsafe.Pointer(&ctrlType))) // get_CurrentControlType
	name := ""
	if isPwd == 0 {
		name = readAndFreeBSTR(el, 23) // get_CurrentName
	}
	return FocusedUIA{
		Found:       true,
		ControlType: ctrlType,
		Name:        name,
		IsPassword:  isPwd != 0,
	}, nil
}

func readAndFreeBSTR(el uintptr, slot uintptr) string {
	var bstr uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(el, slot), el, uintptr(unsafe.Pointer(&bstr)))
	if hr != 0 || bstr == 0 {
		return ""
	}
	defer procSysFreeString.Call(bstr)
	n, _, _ := procSysStringLen.Call(bstr)
	if n == 0 || n > 1024 {
		return ""
	}
	u16 := unsafe.Slice((*uint16)(unsafe.Add(nil, bstr)), int(n))
	return windows.UTF16ToString(u16)
}
