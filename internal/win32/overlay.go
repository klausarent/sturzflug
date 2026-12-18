//go:build windows

package win32

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wsPopup               = 0x80000000
	wsExTopmost           = 0x00000008
	wsExTransparent       = 0x00000020
	wsExToolWindow        = 0x00000080
	wsExLayered           = 0x00080000
	wsExNoActivate        = 0x08000000
	swShowNoActivate      = 4
	swHide                = 0
	ulwAlpha              = 0x00000002
	acSrcOver             = 0x00
	acSrcAlpha            = 0x01
	wdaExcludeFromCapture = 0x00000011
	wmNcHitTest           = 0x0084
	htTransparent         = ^uintptr(0) // -1
	wmAppOverlay          = 0x8001
)

var (
	procRegisterClassExW         = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW          = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow            = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW           = modUser32.NewProc("DefWindowProcW")
	procUpdateLayeredWindow      = modUser32.NewProc("UpdateLayeredWindow")
	procSetWindowDisplayAffinity = modUser32.NewProc("SetWindowDisplayAffinity")
	procPostMessageW             = modUser32.NewProc("PostMessageW")
	procTranslateMessage         = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW         = modUser32.NewProc("DispatchMessageW")
	procGetModuleHandleW         = modKernel32.NewProc("GetModuleHandleW")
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

// OverlayState controls Luno's aura glow and facial expression.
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
	kind    int // 1 = avatar update, 2 = target ring, 3 = hide ring
	state   OverlayState
	label   string
	ringX   int
	ringY   int
	ringMs  int
	ringGen uint64
}

// Overlay renders the glowing Meoluna Luno avatar in the top-right corner and a hollow target ring
// on clicks. Uses HDR-safe UpdateLayeredWindow (premultiplied BGRA), excludes itself from desktop
// capture via WDA_EXCLUDEFROMCAPTURE, and stays click-through via WS_EX_TRANSPARENT + HTTRANSPARENT.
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

// Start launches the dedicated Win32 UI thread for Luno and the click ring.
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
		clsName, _ := windows.UTF16PtrFromString("SturzflugLunoOverlayClass")
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   overlayWndProcCB,
			hInstance:     hInst,
			lpszClassName: clsName,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		exStyle := uintptr(wsExTopmost | wsExTransparent | wsExToolWindow | wsExLayered | wsExNoActivate)
		pillTitle, _ := windows.UTF16PtrFromString("Luno Avatar")
		ringTitle, _ := windows.UTF16PtrFromString("Luno Ziel")

		pillHWND, _, _ := procCreateWindowExW.Call(
			exStyle, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(pillTitle)),
			wsPopup, 0, 0, 128, 128, 0, 0, hInst, 0,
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
			ready <- nil
			return
		}
		_, _, _ = procSetWindowDisplayAffinity.Call(pillHWND, wdaExcludeFromCapture)
		_, _, _ = procSetWindowDisplayAffinity.Call(ringHWND, wdaExcludeFromCapture)

		o.pillHWND.Store(pillHWND)
		o.ringHWND.Store(ringHWND)
		o.renderLunoWindow(pillHWND, StateIdle)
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

// SetStatus updates Luno's mood and status halo.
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
			o.renderLunoWindow(pillHWND, c.state)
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

func (o *Overlay) renderLunoWindow(hwnd uintptr, state OverlayState) {
	bounds, dpi := ActiveMonitorBounds()
	scale := float64(dpi) / 96.0
	if scale < 1.0 {
		scale = 1.0
	}
	size := int(math.Round(84 * scale))
	margin := int(math.Round(16 * scale))
	x := int(bounds.Right) - size - margin
	y := int(bounds.Top) + margin

	img := RenderLunoAvatar(size, state)
	presentLayeredImage(hwnd, x, y, img)
}

// RenderLunoAvatar renders the Meoluna Luno moon mascot at size x size with straight-alpha NRGBA.
func RenderLunoAvatar(size int, state OverlayState) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx := float64(size) * 0.5
	cy := float64(size) * 0.5
	moonR := float64(size) * 0.36

	var auraCol [3]float64
	auraStrength := 0.45
	ringWidth := 0.0
	switch state {
	case StateListening:
		auraCol = [3]float64{34, 211, 238} // Vibrant cyan-teal
		auraStrength = 0.85
		ringWidth = float64(size) * 0.042
	case StateWorking:
		auraCol = [3]float64{251, 191, 36} // Warm amber-gold
		auraStrength = 0.80
		ringWidth = float64(size) * 0.038
	case StateDryRun:
		auraCol = [3]float64{96, 165, 250} // Soft blue
		auraStrength = 0.72
		ringWidth = float64(size) * 0.032
	case StatePrivacyPaused:
		auraCol = [3]float64{239, 68, 68} // Red privacy shield
		auraStrength = 0.82
		ringWidth = float64(size) * 0.042
	case StateError:
		auraCol = [3]float64{244, 63, 94} // Rose
		auraStrength = 0.80
		ringWidth = float64(size) * 0.038
	default:
		auraCol = [3]float64{255, 238, 150} // Soft moonlight halo
		auraStrength = 0.52
	}

	// Normalized crater definitions matching Meoluna's og-image Luno
	type crater struct{ x, y, r, strength float64 }
	craters := []crater{
		{0.52, -0.45, 0.13, 0.14},
		{0.56, 0.36, 0.19, 0.15},
		{-0.63, 0.18, 0.16, 0.12},
		{0.22, 0.72, 0.10, 0.12},
	}

	aa := 1.25 // anti-aliasing feather in pixels

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			fx := float64(px) + 0.5 - cx
			fy := float64(py) + 0.5 - cy
			d := math.Hypot(fx, fy)

			// 1. Soft outer aura glow + active status ring
			var outR, outG, outB, outA float64
			if d > moonR-1.0 {
				glowDist := (d - moonR) / (float64(size)*0.5 - moonR)
				if glowDist < 1.0 {
					t := 1.0 - math.Max(0, glowDist)
					gA := t * t * auraStrength * 0.72
					outR, outG, outB, outA = auraCol[0], auraCol[1], auraCol[2], gA
				}
				if ringWidth > 0 {
					ringCenter := moonR + ringWidth*0.75
					rd := math.Abs(d-ringCenter) - ringWidth*0.45
					if rd < aa {
						rCov := clamp01((aa - rd) / (2.0 * aa))
						outR, outG, outB, outA = blendOver(outR, outG, outB, outA, auraCol[0], auraCol[1], auraCol[2], rCov*0.92)
					}
				}
			}

			// 2. Moon orb body with warm radial sunlight gradient + subtle craters
			if d < moonR+aa {
				cov := clamp01((moonR + aa - d) / (2.0 * aa))
				nx := fx / moonR
				ny := fy / moonR

				// Radial light center upper-left (-0.28, -0.32)
				ld := math.Hypot(nx+0.28, ny+0.32)
				gradT := clamp01(ld / 1.55)
				// Cream-white highlight (#fffdf0) -> warm pale yellow (#fde988) -> rich moon gold (#f1bf46)
				mr := lerp(255, 241, gradT)
				mg := lerp(253, 191, gradT*gradT*0.65+gradT*0.35)
				mb := lerp(235, 72, gradT)

				// Subtle limb shading around edges
				rim := clamp01((d/moonR - 0.78) / 0.22)
				mr -= rim * 12
				mg -= rim * 16
				mb -= rim * 18

				// Subtle moon craters
				for _, cr := range craters {
					cd := math.Hypot(nx-cr.x, ny-cr.y)
					if cd < cr.r {
						edge := smoothstep(cr.r, cr.r*0.72, cd)
						mr = lerp(mr, 214, edge*cr.strength)
						mg = lerp(mg, 178, edge*cr.strength)
						mb = lerp(mb, 82, edge*cr.strength)
					}
				}

				// Soft rosy coral cheeks (#f49797)
				for _, side := range []float64{-1.0, 1.0} {
					chx := (nx - side*0.46) / 0.165
					chy := (ny - 0.08) / 0.095
					chd := math.Hypot(chx, chy)
					if chd < 1.15 {
						chCov := smoothstep(1.15, 0.70, chd) * 0.72
						mr = lerp(mr, 244, chCov)
						mg = lerp(mg, 142, chCov)
						mb = lerp(mb, 146, chCov)
					}
				}

				// Expressive eyes
				eyeRX := 0.085
				eyeRY := 0.135
				if state == StateListening {
					eyeRX = 0.095
					eyeRY = 0.148
				}
				for _, side := range []float64{-1.0, 1.0} {
					ex := side * 0.24
					ey := -0.10
					if state == StatePrivacyPaused {
						// Gentle closed sleepy arc eyes
						dx := nx - ex
						dy := ny - (ey + 0.02)
						arcY := 0.03 * (1.0 - (dx/0.11)*(dx/0.11))
						if math.Abs(dx) <= 0.11 {
							dist := math.Abs(dy - arcY)
							if dist < 0.032 {
								ec := smoothstep(0.032, 0.015, dist)
								mr = lerp(mr, 29, ec)
								mg = lerp(mg, 36, ec)
								mb = lerp(mb, 50, ec)
							}
						}
					} else {
						ed := math.Hypot((nx-ex)/eyeRX, (ny-ey)/eyeRY)
						if ed < 1.18 {
							eCov := smoothstep(1.18, 0.85, ed)
							mr = lerp(mr, 28, eCov)
							mg = lerp(mg, 36, eCov)
							mb = lerp(mb, 52, eCov)
							// Crisp white specular highlight dot
							hd := math.Hypot(nx-(ex+0.025), ny-(ey-0.048))
							if hd < 0.042 {
								hCov := smoothstep(0.042, 0.022, hd)
								mr = lerp(mr, 255, hCov)
								mg = lerp(mg, 255, hCov)
								mb = lerp(mb, 255, hCov)
							}
						}
					}
				}

				// Smile / expression
				if state == StateError {
					// Small surprised 'o' mouth
					md := math.Hypot((nx)/0.07, (ny-0.22)/0.08)
					if md < 1.15 {
						mCov := smoothstep(1.15, 0.80, md)
						mr = lerp(mr, 28, mCov)
						mg = lerp(mg, 36, mCov)
						mb = lerp(mb, 52, mCov)
					}
				} else {
					// Iconic curved happy Luno smile (quadratic U-arc)
					mx := nx
					if math.Abs(mx) <= 0.34 {
						smileDepth := 0.20
						if state == StateListening {
							smileDepth = 0.24
						}
						targetY := 0.14 + smileDepth*(1.0-(mx/0.32)*(mx/0.32))
						// Smooth stroke thickness with rounded ends
						thick := 0.042
						dist := math.Abs(ny - targetY)
						if math.Abs(mx) > 0.30 {
							endX := 0.30
							if mx < 0 {
								endX = -0.30
							}
							dist = math.Hypot(mx-endX, ny-(0.14+smileDepth*(1.0-(0.30/0.32)*(0.30/0.32))))
						}
						if dist < thick+0.02 {
							sCov := smoothstep(thick+0.02, thick-0.01, dist)
							mr = lerp(mr, 28, sCov)
							mg = lerp(mg, 36, sCov)
							mb = lerp(mb, 52, sCov)
						}
					}
				}

				outR, outG, outB, outA = blendOver(outR, outG, outB, outA, mr, mg, mb, cov)
			}

			if outA > 0.002 {
				img.SetNRGBA(px, py, color.NRGBA{
					R: clampByte(outR),
					G: clampByte(outG),
					B: clampByte(outB),
					A: clampByte(outA * 255.0),
				})
			}
		}
	}
	return img
}

// SaveLunoPreviewPNG renders Luno to a PNG file for visual verification.
func SaveLunoPreviewPNG(outPath string, size int, state OverlayState) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	img := RenderLunoAvatar(size, state)
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func (o *Overlay) renderRing(hwnd uintptr, cx, cy int) {
	_, dpi := ActiveMonitorBounds()
	scale := float64(dpi) / 96.0
	if scale < 1.0 {
		scale = 1.0
	}
	size := int(math.Round(68 * scale))
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	center := float64(size) / 2.0
	outerR := center - 2.0*scale
	innerR := outerR - 4.0*scale
	ringCol := color.NRGBA{R: 250, G: 195, B: 40, A: 235}
	dotCol := color.NRGBA{R: 255, G: 75, B: 75, A: 245}

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			dx := float64(px) + 0.5 - center
			dy := float64(py) + 0.5 - center
			d := math.Hypot(dx, dy)
			if d >= innerR && d <= outerR {
				img.SetNRGBA(px, py, ringCol)
			} else if d <= 3.0*scale {
				img.SetNRGBA(px, py, dotCol)
			}
		}
	}
	presentLayeredImage(hwnd, cx-size/2, cy-size/2, img)
}

func presentLayeredImage(hwnd uintptr, x, y int, img *image.NRGBA) {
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

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep(edge0, edge1, x float64) float64 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
}

func clampByte(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(math.Round(v))
}

func blendOver(dstR, dstG, dstB, dstA, srcR, srcG, srcB, srcA float64) (float64, float64, float64, float64) {
	outA := srcA + dstA*(1.0-srcA)
	if outA <= 1e-6 {
		return 0, 0, 0, 0
	}
	outR := (srcR*srcA + dstR*dstA*(1.0-srcA)) / outA
	outG := (srcG*srcA + dstG*dstA*(1.0-srcA)) / outA
	outB := (srcB*srcA + dstB*dstA*(1.0-srcA)) / outA
	return outR, outG, outB, outA
}
