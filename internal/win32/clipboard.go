//go:build windows

package win32

// Zwischenablage-Bild (CF_DIB) für den clipshot-Fluss (K-02/K-03):
// Screenshot als DIB ablegen und den aktuellen DIB-Inhalt hashen,
// damit die Herkunftsprüfung (clipshot.Ledger) Fremdinhalt erkennt.
//
// Ehrliche Grenze: Diese Datei ist cross-kompiliert und vet-geprüft,
// aber nachts ohne Desktop-Lauf nicht runtime-verifiziert. Erster
// echter Lauf mit Klaus am Rechner (Testkatalog-Regel).

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"unsafe"
)

const (
	cfDIB        = 8
	gmemMoveable = 0x0002
)

var (
	procOpenClipboard              = modUser32.NewProc("OpenClipboard")
	procCloseClipboard             = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard             = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData           = modUser32.NewProc("SetClipboardData")
	procGetClipboardData           = modUser32.NewProc("GetClipboardData")
	procIsClipboardFormatAvailable = modUser32.NewProc("IsClipboardFormatAvailable")
	procGlobalAlloc                = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock                 = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock               = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree                 = modKernel32.NewProc("GlobalFree")
	procGlobalSize                 = modKernel32.NewProc("GlobalSize")
	procRtlMoveMemory              = modKernel32.NewProc("RtlMoveMemory")
)

// dibBytes baut ein 32-bpp-DIB (BITMAPINFOHEADER + BGRA, bottom-up)
// aus einem RGBA-Bild. Reine Funktion, ohne Win32-Aufrufe.
func dibBytes(img *image.RGBA) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	const headerSize = 40
	out := make([]byte, headerSize+w*h*4)
	binary.LittleEndian.PutUint32(out[0:], headerSize)
	binary.LittleEndian.PutUint32(out[4:], uint32(int32(w)))
	binary.LittleEndian.PutUint32(out[8:], uint32(int32(h))) // positiv = bottom-up
	binary.LittleEndian.PutUint16(out[12:], 1)               // planes
	binary.LittleEndian.PutUint16(out[14:], 32)              // bpp
	// compression BI_RGB = 0, Rest 0.
	for y := 0; y < h; y++ {
		srcY := b.Min.Y + (h - 1 - y) // bottom-up
		dst := headerSize + y*w*4
		for x := 0; x < w; x++ {
			off := img.PixOffset(b.Min.X+x, srcY)
			out[dst+x*4+0] = img.Pix[off+2] // B
			out[dst+x*4+1] = img.Pix[off+1] // G
			out[dst+x*4+2] = img.Pix[off+0] // R
			out[dst+x*4+3] = 0xFF           // A
		}
	}
	return out
}

// SetClipboardImage legt das Bild als CF_DIB in die Zwischenablage
// und gibt den Inhalts-Hash zurück (für clipshot.Ledger.Record).
func SetClipboardImage(img *image.RGBA) (string, error) {
	data := dibBytes(img)
	if r, _, err := procOpenClipboard.Call(0); r == 0 {
		return "", fmt.Errorf("Zwischenablage nicht öffenbar: %w", err)
	}
	defer procCloseClipboard.Call()
	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		return "", fmt.Errorf("Zwischenablage nicht leerbar: %w", err)
	}
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return "", fmt.Errorf("GlobalAlloc fehlgeschlagen: %w", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return "", fmt.Errorf("GlobalLock fehlgeschlagen: %w", err)
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	procGlobalUnlock.Call(hMem)
	if r, _, err := procSetClipboardData.Call(cfDIB, hMem); r == 0 {
		procGlobalFree.Call(hMem)
		return "", fmt.Errorf("SetClipboardData fehlgeschlagen: %w", err)
	}
	// Ab hier gehört der Speicher dem System — nicht freigeben.
	return HashClipboardBytes(data), nil
}

// ClipboardImageHash hasht den aktuellen CF_DIB-Inhalt.
// "" = kein Bild in der Zwischenablage.
func ClipboardImageHash() string {
	if r, _, _ := procIsClipboardFormatAvailable.Call(cfDIB); r == 0 {
		return ""
	}
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	hMem, _, _ := procGetClipboardData.Call(cfDIB)
	if hMem == 0 {
		return ""
	}
	size, _, _ := procGlobalSize.Call(hMem)
	if size == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(hMem)
	data := make([]byte, int(size))
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&data[0])), ptr, size)
	return HashClipboardBytes(data)
}

// HashClipboardBytes: stabiler Kurz-Hash über DIB-Bytes. Set und Get
// müssen denselben Hash liefern, solange der Inhalt unverändert ist.
func HashClipboardBytes(data []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return fmt.Sprintf("%016x", h.Sum64())
}
