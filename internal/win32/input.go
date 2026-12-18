//go:build windows

package win32

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventFMove        = 0x0001
	mouseEventFLeftDown    = 0x0002
	mouseEventFLeftUp      = 0x0004
	mouseEventFRightDown   = 0x0008
	mouseEventFRightUp     = 0x0010
	mouseEventFWheel       = 0x0800
	mouseEventFVirtualDesk = 0x4000
	mouseEventFAbsolute    = 0x8000

	keyEventFKeyUp   = 0x0002
	keyEventFUnicode = 0x0004
)

var (
	procSendInput = modUser32.NewProc("SendInput")
)

type mouseInput struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// winInput matches the 64-bit Windows INPUT struct (40 bytes total: 4-byte Type + 4-byte pad + 32-byte union).
type winInput struct {
	kind uint32
	_pad uint32
	mi   mouseInput
}

type winKeyInput struct {
	kind uint32
	_pad uint32
	ki   keybdInput
	_ext [8]byte // pad union to 32 bytes matching MOUSEINPUT
}

// Compile-time 64-bit Windows INPUT ABI checks.
var (
	_ [40 - unsafe.Sizeof(winInput{})]byte
	_ [unsafe.Sizeof(winInput{}) - 40]byte
	_ [40 - unsafe.Sizeof(winKeyInput{})]byte
	_ [unsafe.Sizeof(winKeyInput{}) - 40]byte
)

func sendMouseInputs(inputs []winInput) error {
	if len(inputs) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(inputs[0]),
	)
	if int(n) != len(inputs) {
		return fmt.Errorf("SendInput(mouse) sent %d/%d: %w", n, len(inputs), err)
	}
	return nil
}

func sendKeyInputs(inputs []winKeyInput) error {
	if len(inputs) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(inputs[0]),
	)
	if int(n) != len(inputs) {
		return fmt.Errorf("SendInput(kbd) sent %d/%d: %w", n, len(inputs), err)
	}
	return nil
}

// clickButton sends down, waits briefly, then up. Some Windows apps
// (games, custom controls) ignore a down+up pair delivered in one
// SendInput batch with zero dwell time.
func clickButton(downFlag, upFlag uint32) error {
	if err := sendMouseInputs([]winInput{
		{kind: inputMouse, mi: mouseInput{dwFlags: downFlag}},
	}); err != nil {
		return err
	}
	time.Sleep(14 * time.Millisecond)
	return sendMouseInputs([]winInput{
		{kind: inputMouse, mi: mouseInput{dwFlags: upFlag}},
	})
}

// MoveAndClick moves to physical pixel (x, y) on the virtual desktop and clicks.
// button: "left" (default), "right", or "double".
func MoveAndClick(x, y int, button string) error {
	vdesk := VirtualDesktopBounds()
	nx, ny := ToVirtualDesktopNormalized(x, y, vdesk)
	moveFlag := uint32(mouseEventFMove | mouseEventFAbsolute | mouseEventFVirtualDesk)

	if err := sendMouseInputs([]winInput{{
		kind: inputMouse,
		mi:   mouseInput{dx: nx, dy: ny, dwFlags: moveFlag},
	}}); err != nil {
		return err
	}
	time.Sleep(18 * time.Millisecond)

	switch strings.ToLower(strings.TrimSpace(button)) {
	case "right":
		return clickButton(mouseEventFRightDown, mouseEventFRightUp)
	case "double":
		if err := clickButton(mouseEventFLeftDown, mouseEventFLeftUp); err != nil {
			return err
		}
		time.Sleep(45 * time.Millisecond)
		return clickButton(mouseEventFLeftDown, mouseEventFLeftUp)
	default:
		return clickButton(mouseEventFLeftDown, mouseEventFLeftUp)
	}
}

// ScrollWheel sends vertical scroll ticks (positive = up, negative = down).
func ScrollWheel(notches int) error {
	if notches == 0 {
		return nil
	}
	delta := int32(notches * 120)
	return sendMouseInputs([]winInput{{
		kind: inputMouse,
		mi:   mouseInput{mouseData: uint32(delta), dwFlags: mouseEventFWheel},
	}})
}

// PressHotkey presses a chord like ["ctrl", "z"] or ["alt", "left"] and always releases modifiers.
func PressHotkey(keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	vks := make([]uint16, 0, len(keys))
	for _, k := range keys {
		vk, ok := lookupVK(k)
		if !ok {
			return fmt.Errorf("unbekannte Taste: %q", k)
		}
		vks = append(vks, vk)
	}
	down := make([]winKeyInput, 0, len(vks))
	for _, vk := range vks {
		down = append(down, winKeyInput{kind: inputKeyboard, ki: keybdInput{wVk: vk}})
	}
	up := make([]winKeyInput, 0, len(vks))
	for i := len(vks) - 1; i >= 0; i-- {
		up = append(up, winKeyInput{kind: inputKeyboard, ki: keybdInput{wVk: vks[i], dwFlags: keyEventFKeyUp}})
	}
	if err := sendKeyInputs(down); err != nil {
		_ = sendKeyInputs(up)
		return err
	}
	time.Sleep(25 * time.Millisecond)
	return sendKeyInputs(up)
}

// TypeText injects UTF-8 text (including German umlauts ä, ö, ü, ß and UTF-16 surrogates)
// directly via SendInput KEYEVENTF_UNICODE without ever modifying the user's clipboard.
func TypeText(text string, shouldAbort func() bool) error {
	if text == "" {
		return nil
	}
	units := utf16.Encode([]rune(text))
	for _, u := range units {
		if shouldAbort != nil && shouldAbort() {
			// Abort is an error, never silent success (Codex PR6:
			// cancelled typing was reported as typed+sent).
			return fmt.Errorf("Texteingabe abgebrochen")
		}
		if err := sendKeyInputs([]winKeyInput{
			{kind: inputKeyboard, ki: keybdInput{wScan: u, dwFlags: keyEventFUnicode}},
			{kind: inputKeyboard, ki: keybdInput{wScan: u, dwFlags: keyEventFUnicode | keyEventFKeyUp}},
		}); err != nil {
			return err
		}
	}
	return nil
}

func lookupVK(name string) (uint16, bool) {
	k := strings.ToLower(strings.TrimSpace(name))
	switch k {
	case "ctrl", "control", "strg":
		return 0x11, true
	case "alt", "menu":
		return 0x12, true
	case "shift", "umschalt":
		return 0x10, true
	case "win", "meta", "super":
		return 0x5B, true
	case "enter", "return":
		return 0x0D, true
	case "tab":
		return 0x09, true
	case "esc", "escape":
		return 0x1B, true
	case "space", "leer":
		return 0x20, true
	case "backspace", "rück":
		return 0x08, true
	case "delete", "del", "entf":
		return 0x2E, true
	case "left", "links":
		return 0x25, true
	case "up", "hoch":
		return 0x26, true
	case "right", "rechts":
		return 0x27, true
	case "down", "runter":
		return 0x28, true
	case "home", "pos1":
		return 0x24, true
	case "end", "ende":
		return 0x23, true
	case "pageup", "pgup":
		return 0x21, true
	case "pagedown", "pgdn":
		return 0x22, true
	case "f1":
		return 0x70, true
	case "f2":
		return 0x71, true
	case "f3":
		return 0x72, true
	case "f4":
		return 0x73, true
	case "f5":
		return 0x74, true
	case "f6":
		return 0x75, true
	case "f7":
		return 0x76, true
	case "f8":
		return 0x77, true
	case "f9":
		return 0x78, true
	case "f10":
		return 0x79, true
	case "f11":
		return 0x7A, true
	case "f12":
		return 0x7B, true
	}
	if len(k) == 1 {
		ch := k[0]
		if ch >= 'a' && ch <= 'z' {
			return uint16(ch - 'a' + 'A'), true
		}
		if ch >= '0' && ch <= '9' {
			return uint16(ch), true
		}
	}
	return 0, false
}
