//go:build windows

package win32

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	biRGB         = 0
	dibRGBColors  = 0
	srccopy       = 0x00CC0020
	captureBlt    = 0x40000000
)

var (
	modGdi32 = windows.NewLazySystemDLL("gdi32.dll")

	procGetDC                  = modUser32.NewProc("GetDC")
	procReleaseDC              = modUser32.NewProc("ReleaseDC")
	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection       = modGdi32.NewProc("CreateDIBSection")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procGdiFlush               = modGdi32.NewProc("GdiFlush")
)

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

// ScreenFrame holds a captured monitor image in standard RGBA together with its physical origin
// and the foreground window identity captured at the exact same instant (for privacy & focus binding).
type ScreenFrame struct {
	Image      *image.RGBA
	Bounds     Rect // Physical screen bounds of the captured monitor
	DPI        uint32
	Window     WindowIdentity
	CapturedAt time.Time
	CaptureMs  float64
}

// Capturer keeps a reusable GDI memory DC and DIBSection for fast, HDR-safe Windows 11 capture.
// On Windows 11 DWM, BitBlt automatically receives the compositor's SDR-tonemapped desktop surface,
// avoiding DXGI HDR FP16 washout and hybrid-GPU DXGI_ERROR_UNSUPPORTED failures.
type Capturer struct {
	mu      sync.Mutex
	memDC   uintptr
	hBitmap uintptr
	oldObj  uintptr
	bits    unsafe.Pointer
	bufW    int
	bufH    int

	latest atomic.Pointer[ScreenFrame]
}

// NewCapturer creates a new reusable desktop capturer.
func NewCapturer() *Capturer {
	return &Capturer{}
}

// StartBackgroundLoop continuously refreshes the latest monitor frame in RAM (Skydive-style),
// so mid-sentence grounding has 0 ms capture latency.
func (c *Capturer) StartBackgroundLoop(ctx context.Context, interval time.Duration) {
	if interval < 150*time.Millisecond {
		interval = 350 * time.Millisecond
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if f, err := c.CaptureActiveMonitor(); err == nil && f != nil {
				c.latest.Store(f)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// LatestFrameForWindow returns the cached frame only if fresher than maxAge AND captured
// for the exact same foreground HWND and monitor bounds; otherwise captures a fresh bound frame.
func (c *Capturer) LatestFrameForWindow(expectedHWND uintptr, maxAge time.Duration) (*ScreenFrame, error) {
	curBounds, _ := ActiveMonitorBounds()
	if f := c.latest.Load(); f != nil && time.Since(f.CapturedAt) <= maxAge &&
		expectedHWND != 0 && f.Window.HWND == expectedHWND && f.Bounds == curBounds {
		return f, nil
	}
	f, err := c.CaptureActiveMonitor()
	if err == nil && f != nil {
		c.latest.Store(f)
	}
	return f, err
}

// Close releases all GDI resources.
func (c *Capturer) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseLocked()
}

func (c *Capturer) releaseLocked() {
	if c.memDC != 0 {
		if c.oldObj != 0 {
			_, _, _ = procSelectObject.Call(c.memDC, c.oldObj)
			c.oldObj = 0
		}
		_, _, _ = procDeleteDC.Call(c.memDC)
		c.memDC = 0
	}
	if c.hBitmap != 0 {
		_, _, _ = procDeleteObject.Call(c.hBitmap)
		c.hBitmap = 0
	}
	c.bits = nil
	c.bufW = 0
	c.bufH = 0
}

func (c *Capturer) ensureBufferLocked(screenDC uintptr, w, h int) error {
	if c.memDC != 0 && c.hBitmap != 0 && c.bits != nil && c.bufW == w && c.bufH == h {
		return nil
	}
	c.releaseLocked()

	memDC, _, err := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return fmt.Errorf("CreateCompatibleDC failed: %w", err)
	}

	var bi bitmapInfo
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(h) // top-down DIB
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = biRGB

	var bits unsafe.Pointer
	hBmp, _, err := procCreateDIBSection.Call(
		memDC,
		uintptr(unsafe.Pointer(&bi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBmp == 0 || bits == nil {
		_, _, _ = procDeleteDC.Call(memDC)
		return fmt.Errorf("CreateDIBSection(%dx%d) failed: %w", w, h, err)
	}

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	c.memDC = memDC
	c.hBitmap = hBmp
	c.oldObj = oldObj
	c.bits = bits
	c.bufW = w
	c.bufH = h
	return nil
}

// CaptureActiveMonitor grabs the active monitor in physical pixels into an *image.RGBA,
// recording the foreground window identity right around the capture for fail-closed privacy checks.
func (c *Capturer) CaptureActiveMonitor() (*ScreenFrame, error) {
	fgBefore, _ := ForegroundSnapshot()
	bounds, dpi := ActiveMonitorBounds()
	frame, err := c.CaptureRect(bounds, dpi)
	if err != nil {
		return nil, err
	}
	fgAfter, _ := ForegroundSnapshot()
	if fgBefore.HWND != 0 && fgAfter.HWND != 0 && fgBefore.HWND == fgAfter.HWND {
		frame.Window = fgAfter
	} else {
		// Window switched mid-capture -> leave HWND=0 so caller knows provenance is unverified.
		frame.Window = WindowIdentity{HasPasswordFields: fgBefore.HasPasswordFields || fgAfter.HasPasswordFields}
	}
	return frame, nil
}

// CaptureRect grabs an arbitrary physical screen rectangle into an *image.RGBA.
func (c *Capturer) CaptureRect(bounds Rect, dpi uint32) (*ScreenFrame, error) {
	t0 := time.Now()
	w := bounds.Width()
	h := bounds.Height()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid capture bounds: %dx%d", w, h)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	screenDC, _, err := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, fmt.Errorf("GetDC(0) failed: %w", err)
	}
	defer procReleaseDC.Call(0, screenDC)

	if err := c.ensureBufferLocked(screenDC, w, h); err != nil {
		return nil, err
	}

	ok, _, err := procBitBlt.Call(
		c.memDC,
		0, 0,
		uintptr(w), uintptr(h),
		screenDC,
		uintptr(bounds.Left), uintptr(bounds.Top),
		srccopy,
	)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt failed: %w", err)
	}
	_, _, _ = procGdiFlush.Call()

	nBytes := w * h * 4
	src := unsafe.Slice((*byte)(c.bits), nBytes)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	dst := img.Pix

	// Convert top-down BGRA -> RGBA in a tight linear loop.
	for i := 0; i < nBytes; i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 255
	}

	return &ScreenFrame{
		Image:      img,
		Bounds:     bounds,
		DPI:        dpi,
		CapturedAt: time.Now(),
		CaptureMs:  float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

// DownscaleRGBA resizes src into maxW x maxH preserving aspect ratio using fast bilinear sampling.
// Returns src directly if it already fits inside maxW x maxH.
func DownscaleRGBA(src *image.RGBA, maxW, maxH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxW && sh <= maxH) {
		return src
	}
	scaleX := float64(maxW) / float64(sw)
	scaleY := float64(maxH) / float64(sh)
	scale := scaleX
	if scaleY < scale {
		scale = scaleY
	}
	dw := int(float64(sw)*scale + 0.5)
	dh := int(float64(sh)*scale + 0.5)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xRatio := float64(sw) / float64(dw)
	yRatio := float64(sh) / float64(dh)
	srcPix := src.Pix
	dstPix := dst.Pix
	srcStride := src.Stride
	dstStride := dst.Stride

	for y := 0; y < dh; y++ {
		sy := int(float64(y)*yRatio) + sb.Min.Y
		if sy >= sb.Max.Y {
			sy = sb.Max.Y - 1
		}
		srcRow := (sy - sb.Min.Y) * srcStride
		dstRow := y * dstStride
		for x := 0; x < dw; x++ {
			sx := int(float64(x)*xRatio) + sb.Min.X
			if sx >= sb.Max.X {
				sx = sb.Max.X - 1
			}
			si := srcRow + (sx-sb.Min.X)*4
			di := dstRow + x*4
			dstPix[di] = srcPix[si]
			dstPix[di+1] = srcPix[si+1]
			dstPix[di+2] = srcPix[si+2]
			dstPix[di+3] = 255
		}
	}
	return dst
}

// CropRGBA extracts a sub-image copy clamped to src bounds.
func CropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	if r.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	w, h := r.Dx(), r.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcOff := src.PixOffset(r.Min.X, r.Min.Y+y)
		dstOff := out.PixOffset(0, y)
		copy(out.Pix[dstOff:dstOff+w*4], src.Pix[srcOff:srcOff+w*4])
	}
	return out
}

// EncodeJPEG encodes an image to JPEG bytes.
func EncodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(96 * 1024)
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
