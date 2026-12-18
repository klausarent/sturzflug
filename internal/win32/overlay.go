//go:build windows

package win32

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wsPopup              = 0x80000000
	wsExTopmost          = 0x00000008
	wsExTransparent      = 0x00000020
	wsExToolWindow       = 0x00000080
	wsExLayered          = 0x00080000
	wsExNoActivate       = 0x08000000
	swShowNoActivate     = 4
	swHide               = 0
	ulwAlpha             = 0x00000002
	acSrcOver            = 0x00
	acSrcAlpha           = 0x01
	wdaExcludeFromCapture = 0x00000011
	wmNcHitTest          = 0x0084
	htTransparent        = ^uintptr(0) // -1
	wmAppOverlay         = 0x8001
)

var (
	procRegisterClassExW          = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW           = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow             = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW            = modUser32.NewProc("DefWindowProcW")
	procUpdateLayeredWindow       = modUser32.NewProc("UpdateLayeredWindow")
	procSetWindowDisplayAffinity  = modUser32.NewProc("SetWindowDisplayAffinity")
	procPostMessageW              = modUser32.NewProc("PostMessageW")
	procTranslateMessage          = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW          = modUser32.NewProc("DispatchMessageW")
	procGetModuleHandleW          = modKernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winSize struct {
	cx int32
	cy int32
}

type blendFunction struct {
	blendOp             byte
	blendFlags          byte
	sourceConstantAlpha byte
	alphaFormat         byte
}

// OverlayState controls the top-right status pill color and indicator.
type OverlayState int

const (
	StateIdle OverlayState = iota
	StateListening
	StateWorking
	StateDryRun
	StatePrivacyPaused
	StateError
)

type overlayCmd struct {
	kind    int // 1 = pill update, 2 = target ring, 3 = hide ring
	state   OverlayState
	label   string
	ringX   int
	ringY   int
	ringMs  int
	ringGen uint64
}

// Overlay manages two tiny HDR-safe layered windows (top-right status pill + hollow click ring).
// Never fullscreen, excluded from desktop capture via WDA_EXCLUDEFROMCAPTURE, and click-through
// via WS_EX_TRANSPARENT + WM_NCHITTEST -> HTTRANSPARENT.
type Overlay struct {
	enabled  bool
	running  atomic.Bool
	ringGen  atomic.Uint64
	pillHWND atomic.Uintptr
	ringHWND atomic.Uintptr
	cmdMu    sync.Mutex
	cmds     []overlayCmd
	doneCh   chan struct{}
}

var overlayWndProcCB = syscall.NewCallback(overlayWndProc)

func overlayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmNcHitTest {
		return htTransparent
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

// NewOverlay creates a new native Win32 layered overlay controller.
func NewOverlay(enabled bool) *Overlay {
	return &Overlay{enabled: enabled}
}

// Start launches the dedicated Win32 UI thread for the status pill and click ring.
func (o *Overlay) Start() error {
	if !o.enabled || o.running.Swap(true) {
		return nil
	}
	o.doneCh = make(chan struct{})
	ready := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(o.doneCh)

		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsName, _ := windows.UTF16PtrFromString("SturzflugOverlayClass")
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   overlayWndProcCB,
			hInstance:     hInst,
			lpszClassName: clsName,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		exStyle := uintptr(wsExTopmost | wsExTransparent | wsExToolWindow | wsExLayered | wsExNoActivate)
		pillTitle, _ := windows.UTF16PtrFromString("Sturzflug Status")
		ringTitle, _ := windows.UTF16PtrFromString("Sturzflug Ziel")

		pillHWND, _, _ := procCreateWindowExW.Call(
			exStyle, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(pillTitle)),
			wsPopup, 0, 0, 260, 44, 0, 0, hInst, 0,
		)
		ringHWND, _, _ := procCreateWindowExW.Call(
			exStyle, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(ringTitle)),
			wsPopup, 0, 0, 76, 76, 0, 0, hInst, 0,
		)
		if pillHWND == 0 || ringHWND == 0 {
			if ringHWND != 0 {
				_, _, _ = procDestroyWindow.Call(ringHWND)
			}
			if pillHWND != 0 {
				_, _, _ = procDestroyWindow.Call(pillHWND)
			}
			o.running.Store(false)
			ready <- nil // non-fatal: run headless if overlay creation fails
			return
		}
		_, _, _ = procSetWindowDisplayAffinity.Call(pillHWND, wdaExcludeFromCapture)
		_, _, _ = procSetWindowDisplayAffinity.Call(ringHWND, wdaExcludeFromCapture)

		o.pillHWND.Store(pillHWND)
		o.ringHWND.Store(ringHWND)
		o.renderPill(pillHWND, StateIdle, "STURZFLUG  [F9]")
		_, _, _ = procShowWindow.Call(pillHWND, swShowNoActivate)
		ready <- nil

		var msg winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			if msg.message == wmAppOverlay {
				o.drainCommands(pillHWND, ringHWND)
				continue
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		_, _, _ = procDestroyWindow.Call(ringHWND)
		_, _, _ = procDestroyWindow.Call(pillHWND)
	}()

	return <-ready
}

// Stop tears down the overlay windows cleanly.
func (o *Overlay) Stop() {
	if !o.running.Swap(false) {
		return
	}
	if hwnd := o.pillHWND.Load(); hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmQuit, 0, 0)
	}
	<-o.doneCh
}

// SetStatus updates the top-right status pill.
func (o *Overlay) SetStatus(state OverlayState, label string) {
	if !o.enabled || !o.running.Load() {
		return
	}
	o.enqueue(overlayCmd{kind: 1, state: state, label: label})
}

// FlashTargetRing briefly displays a hollow luminous ring around physical coordinate (x, y).
func (o *Overlay) FlashTargetRing(x, y int, durationMs int) {
	if !o.enabled || !o.running.Load() {
		return
	}
	if durationMs <= 0 {
		durationMs = 450
	}
	o.enqueue(overlayCmd{kind: 2, ringX: x, ringY: y, ringMs: durationMs})
}

func (o *Overlay) enqueue(cmd overlayCmd) {
	o.cmdMu.Lock()
	o.cmds = append(o.cmds, cmd)
	o.cmdMu.Unlock()
	if hwnd := o.pillHWND.Load(); hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppOverlay, 0, 0)
	}
}

func (o *Overlay) drainCommands(pillHWND, ringHWND uintptr) {
	o.cmdMu.Lock()
	batch := o.cmds
	o.cmds = nil
	o.cmdMu.Unlock()

	for _, c := range batch {
		switch c.kind {
		case 1:
			o.renderPill(pillHWND, c.state, c.label)
		case 2:
			gen := o.ringGen.Add(1)
			o.renderRing(ringHWND, c.ringX, c.ringY)
			_, _, _ = procShowWindow.Call(ringHWND, swShowNoActivate)
			ms := c.ringMs
			go func(myGen uint64) {
				time.Sleep(time.Duration(ms) * time.Millisecond)
				if o.running.Load() && o.ringGen.Load() == myGen {
					o.enqueue(overlayCmd{kind: 3, ringGen: myGen})
				}
			}(gen)
		case 3:
			if c.ringGen == 0 || o.ringGen.Load() == c.ringGen {
				_, _, _ = procShowWindow.Call(ringHWND, swHide)
			}
		}
	}
}

func (o *Overlay) renderPill(hwnd uintptr, state OverlayState, label string) {
	bounds, dpi := ActiveMonitorBounds()
	scale := float64(dpi) / 96.0
	if scale < 1.0 {
		scale = 1.0
	}
	w := int(math.Round(240 * scale))
	h := int(math.Round(38 * scale))
	margin := int(math.Round(18 * scale))
	x := int(bounds.Right) - w - margin
	y := int(bounds.Top) + margin

	var accent color.RGBA
	switch state {
	case StateListening:
		accent = color.RGBA{R: 16, G: 205, B: 185, A: 255} // Teal
	case StateWorking:
		accent = color.RGBA{R: 245, G: 175, B: 45, A: 255} // Amber
	case StateDryRun:
		accent = color.RGBA{R: 96, G: 165, B: 250, A: 255} // Blue
	case StatePrivacyPaused:
		accent = color.RGBA{R: 239, G: 68, B: 68, A: 255} // Red
	case StateError:
		accent = color.RGBA{R: 244, G: 63, B: 94, A: 255} // Rose
	default:
		accent = color.RGBA{R: 52, G: 211, B: 153, A: 255} // Emerald
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 18, G: 22, B: 30, A: 222}
	border := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 195}
	radius := float64(h) / 2.0

	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			dist := roundedRectSDF(float64(px)+0.5, float64(py)+0.5, float64(w), float64(h), radius)
			if dist <= 0 {
				c := bg
				if dist > -2.0*scale {
					c = border
				}
				img.SetRGBA(px, py, c)
			}
		}
	}

	// Draw glowing status dot on the left.
	dotX := float64(h) * 0.55
	dotY := float64(h) * 0.5
	dotR := float64(h) * 0.21
	for py := 0; py < h; py++ {
		for px := 0; px < h; px++ {
			dx := float64(px) + 0.5 - dotX
			dy := float64(py) + 0.5 - dotY
			if dx*dx+dy*dy <= dotR*dotR {
				img.SetRGBA(px, py, accent)
			}
		}
	}

	// Render crisp bitmap 5x7 label text next to the status dot.
	textScale := int(math.Max(1, math.Round(1.6*scale)))
	startX := int(math.Round(float64(h) * 1.05))
	startY := (h - 7*textScale) / 2
	drawSimpleText(img, startX, startY, textScale, label, color.RGBA{R: 242, G: 246, B: 252, A: 255})

	presentLayeredImage(hwnd, x, y, img)
}

func (o *Overlay) renderRing(hwnd uintptr, cx, cy int) {
	_, dpi := ActiveMonitorBounds()
	scale := float64(dpi) / 96.0
	if scale < 1.0 {
		scale = 1.0
	}
	size := int(math.Round(68 * scale))
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	center := float64(size) / 2.0
	outerR := center - 2.0*scale
	innerR := outerR - 4.0*scale
	ringCol := color.RGBA{R: 250, G: 195, B: 40, A: 235}
	dotCol := color.RGBA{R: 255, G: 75, B: 75, A: 245}

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			dx := float64(px) + 0.5 - center
			dy := float64(py) + 0.5 - center
			d := math.Hypot(dx, dy)
			if d >= innerR && d <= outerR {
				img.SetRGBA(px, py, ringCol)
			} else if d <= 3.0*scale {
				img.SetRGBA(px, py, dotCol)
			}
		}
	}
	presentLayeredImage(hwnd, cx-size/2, cy-size/2, img)
}

func roundedRectSDF(x, y, w, h, r float64) float64 {
	cx := w / 2.0
	cy := h / 2.0
	qx := math.Abs(x-cx) - (cx - r)
	qy := math.Abs(y-cy) - (cy - r)
	ox := math.Max(qx, 0)
	oy := math.Max(qy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0) - r
}

func presentLayeredImage(hwnd uintptr, x, y int, img *image.RGBA) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)

	var bi bitmapInfo
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(h)
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = biRGB

	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		return
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldObj)

	dst := unsafe.Slice((*byte)(bits), w*h*4)
	src := img.Pix
	// UpdateLayeredWindow requires premultiplied BGRA pixels.
	for i := 0; i < len(src); i += 4 {
		a := uint32(src[i+3])
		dst[i] = byte(uint32(src[i+2]) * a / 255)   // B
		dst[i+1] = byte(uint32(src[i+1]) * a / 255) // G
		dst[i+2] = byte(uint32(src[i]) * a / 255)   // R
		dst[i+3] = byte(a)                          // A
	}

	ptDst := Point{X: int32(x), Y: int32(y)}
	sz := winSize{cx: int32(w), cy: int32(h)}
	ptSrc := Point{X: 0, Y: 0}
	bf := blendFunction{
		blendOp:             acSrcOver,
		sourceConstantAlpha: 255,
		alphaFormat:         acSrcAlpha,
	}
	_, _, _ = procUpdateLayeredWindow.Call(
		hwnd,
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		memDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&bf)),
		ulwAlpha,
	)
}

// Compact 5x7 uppercase/ASCII bitmap glyphs for crisp dependency-free HUD status labels.
var font5x7 = map[rune][7]byte{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x12, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'Ä': {0x0A, 0x00, 0x0E, 0x11, 0x1F, 0x11, 0x11},
	'Ö': {0x0A, 0x00, 0x0E, 0x11, 0x11, 0x11, 0x0E},
	'Ü': {0x0A, 0x00, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	':': {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x06, 0x06},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
}

func drawSimpleText(img *image.RGBA, x, y, scale int, s string, col color.RGBA) {
	b := img.Bounds()
	curX := x
	for _, r := range []rune(s) {
		if r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		} else if r == 'ä' {
			r = 'Ä'
		} else if r == 'ö' {
			r = 'Ö'
		} else if r == 'ü' {
			r = 'Ü'
		}
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if bits&(1<<(4-colIdx)) != 0 {
					for sy := 0; sy < scale; sy++ {
						for sx := 0; sx < scale; sx++ {
							px := curX + colIdx*scale + sx
							py := y + row*scale + sy
							if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
								img.SetRGBA(px, py, col)
							}
						}
					}
				}
			}
		}
		curX += 6 * scale
		if curX >= b.Max.X-10 {
			break
		}
	}
}
