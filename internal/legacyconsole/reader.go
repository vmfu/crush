//go:build windows

package legacyconsole

import (
	"errors"
	"io"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// Console input event types and control key states (Win32).
const (
	keyEvent              = 0x0001
	mouseEvent            = 0x0002
	windowBufferSizeEvent = 0x0004
	focusEvent            = 0x0010

	rightAltPressed  = 0x0001
	leftAltPressed   = 0x0002
	rightCtrlPressed = 0x0004
	leftCtrlPressed  = 0x0008
	shiftPressed     = 0x0010
	enhancedKey      = 0x0100
)

// Virtual key codes the reader distinguishes.
const (
	vkCancel   = 0x03
	vkBack     = 0x08
	vkTab      = 0x09
	vkClear    = 0x0c
	vkReturn   = 0x0d
	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkPause    = 0x13
	vkCapital  = 0x14
	vkEscape   = 0x1b
	vkSpace    = 0x20
	vkPrior    = 0x21
	vkNext     = 0x22
	vkEnd      = 0x23
	vkHome     = 0x24
	vkLeft     = 0x25
	vkUp       = 0x26
	vkRight    = 0x27
	vkDown     = 0x28
	vkSnapshot = 0x2c
	vkInsert   = 0x2d
	vkDelete   = 0x2e
	vkLWin     = 0x5b
	vkRWin     = 0x5c
	vkApps     = 0x5d
	vkNumlock  = 0x90
	vkF1       = 0x70
	vkF12      = 0x7b
)

// keyEventRecord mirrors KEY_EVENT_RECORD (16 bytes, the size of the
// inputRecord union).
type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(keyEventRecord{})-16] // the record must fill the union

var ErrClosed = errors.New("legacyconsole: reader closed")

// Reader turns console input records into the xterm key sequences a
// terminal parser expects and reports screen buffer size changes. It reads
// CONIN$ in a goroutine; Read serves the decoded bytes.
type Reader struct {
	h         Handle
	prevMode  uint32
	ch        chan []byte
	resize    chan struct{}
	done      chan struct{}
	pumpDone  chan struct{}
	closed    atomic.Bool
	pending   []byte
	err       error
	surrogate rune // a high surrogate waiting for its low half
}

// OpenReader opens the console input, switches it to raw window input and
// starts reading. Close restores the previous input mode.
func OpenReader() (*Reader, error) {
	h, err := OpenInput()
	if err != nil {
		return nil, err
	}
	mode, err := h.getMode()
	if err != nil {
		h.Close()
		return nil, err
	}
	r := &Reader{
		h:        h,
		prevMode: mode,
		ch:       make(chan []byte, 16),
		resize:   make(chan struct{}, 1),
		done:     make(chan struct{}),
		pumpDone: make(chan struct{}),
	}
	// No line buffering, echo or processing: every key arrives as a record.
	// Quick Edit stays as the user had it; window events report resizes.
	newMode := mode &^ (enableLineInput | enableEchoInput | enableProcessedInput | enableMouseInput | enableVirtualTerminalInput)
	newMode |= enableWindowInput | enableExtendedFlags
	if err := h.setMode(newMode); err != nil {
		h.Close()
		return nil, err
	}
	go func() {
		defer close(r.pumpDone)
		r.pump()
	}()
	return r, nil
}

// Cancel closes the reader; it is what Bubble Tea's cancel reader looks
// for on a custom input, so a blocked Read ends at shutdown.
func (r *Reader) Cancel() bool {
	return r.Close() == nil
}

// SizeChanges receives a value whenever the screen buffer size changes.
func (r *Reader) SizeChanges() <-chan struct{} {
	return r.resize
}

// Read returns decoded key sequences; it blocks until one arrives and ends
// with io.EOF once the reader is closed.
func (r *Reader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 {
		select {
		case chunk, ok := <-r.ch:
			if !ok {
				if r.err != nil {
					return 0, r.err
				}
				return 0, io.EOF
			}
			r.pending = chunk
			continue
		case <-r.done:
			// Closed: whatever was decoded before is still served.
			select {
			case chunk, ok := <-r.ch:
				if !ok {
					return 0, io.EOF
				}
				r.pending = chunk
				continue
			default:
				return 0, io.EOF
			}
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

// Close stops the reader and restores the console input mode. A blocking
// console read is woken with a harmless key-up record.
func (r *Reader) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}
	close(r.done)
	wake := inputRecord{EventType: keyEvent}
	k := (*keyEventRecord)(unsafe.Pointer(&wake.Event[0]))
	k.VirtualKeyCode = vkF12 // key up of F12: decoded to nothing
	r.h.writeRecords([]inputRecord{wake})
	// The handle is closed only once the pump has left ReadConsoleInputW:
	// closing it under a pending console read is undefined behaviour.
	select {
	case <-r.pumpDone:
	case <-time.After(2 * time.Second):
	}
	err := r.h.setMode(r.prevMode)
	r.h.Close()
	return err
}

func (r *Reader) pump() {
	defer close(r.ch)
	var records [64]inputRecord
	for {
		var n uint32
		if err := boolCall(procReadConsoleInputW, uintptr(r.h), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n))); err != nil {
			if r.closed.Load() {
				return
			}
			r.err = err
			return
		}
		if r.closed.Load() {
			return
		}
		var buf []byte
		for i := 0; i < int(n); i++ {
			switch records[i].EventType {
			case keyEvent:
				k := (*keyEventRecord)(unsafe.Pointer(&records[i].Event[0]))
				buf = append(buf, r.encodeKey(*k)...)
			case windowBufferSizeEvent:
				select {
				case r.resize <- struct{}{}:
				default:
				}
			}
		}
		if len(buf) == 0 {
			continue
		}
		select {
		case r.ch <- buf:
		case <-r.done:
			return
		}
	}
}

// encodeKey converts one key record into xterm input. The sequences are the
// ones Bubble Tea's parser understands: CSI letters for arrows, home and
// end, CSI tilde codes for the rest, ESC O for F1 to F4, ESC as the Alt
// prefix, control bytes for Ctrl combinations.
func (r *Reader) encodeKey(k keyEventRecord) []byte {
	if k.KeyDown == 0 {
		return nil
	}
	ctrl := k.ControlKeyState&(leftCtrlPressed|rightCtrlPressed) != 0
	alt := k.ControlKeyState&(leftAltPressed|rightAltPressed) != 0
	shift := k.ControlKeyState&shiftPressed != 0
	// Right Alt with left Ctrl is AltGr on many layouts: it types a character.
	altGr := k.ControlKeyState&rightAltPressed != 0 && k.ControlKeyState&leftCtrlPressed != 0 && k.UnicodeChar >= 0x20
	mod := 1
	if shift {
		mod += 1
	}
	if alt && !altGr {
		mod += 2
	}
	if ctrl && !altGr {
		mod += 4
	}
	csi := func(final byte) []byte {
		if mod == 1 {
			return []byte{'\x1b', '[', final}
		}
		return []byte("\x1b[1;" + itoa(mod) + string(final))
	}
	tilde := func(code int) []byte {
		if mod == 1 {
			return []byte("\x1b[" + itoa(code) + "~")
		}
		return []byte("\x1b[" + itoa(code) + ";" + itoa(mod) + "~")
	}
	prefix := func(s string) []byte {
		if alt && !altGr {
			return append([]byte("\x1b"), s...)
		}
		return []byte(s)
	}
	var seq []byte
	switch vk := k.VirtualKeyCode; {
	case vk == vkReturn:
		seq = prefix(tern(ctrl, "\n", "\r"))
	case vk == vkTab:
		switch {
		case ctrl:
			seq = nil
		case shift:
			seq = []byte("\x1b[Z")
		default:
			seq = prefix("\t")
		}
	case vk == vkBack || vk == vkClear:
		switch {
		case ctrl:
			seq = []byte("\x08")
		default:
			seq = prefix("\x7f")
		}
	case vk == vkEscape:
		seq = []byte("\x1b")
	case vk >= vkLeft && vk <= vkDown:
		seq = csi("DACB"[vk-vkLeft]) // left, up, right, down in VK order
	case vk == vkHome:
		seq = csi('H')
	case vk == vkEnd:
		seq = csi('F')
	case vk == vkInsert:
		seq = tilde(2)
	case vk == vkDelete:
		seq = tilde(3)
	case vk == vkPrior:
		seq = tilde(5)
	case vk == vkNext:
		seq = tilde(6)
	case vk >= vkF1 && vk <= vkF12:
		seq = functionKey(vk, mod)
	case vk == vkSpace:
		if ctrl {
			seq = []byte("\x00")
		} else {
			seq = prefix(" ")
		}
	case vk == vkCancel:
		seq = []byte("\x03") // Ctrl+Break
	case vk == vkShift || vk == vkControl || vk == vkMenu || vk == vkPause || vk == vkCapital || vk == vkNumlock ||
		vk == vkSnapshot || vk == vkLWin || vk == vkRWin || vk == vkApps:
		seq = nil
	default:
		seq = r.character(rune(k.UnicodeChar), alt && !altGr, ctrl)
	}
	if seq == nil {
		return nil
	}
	out := make([]byte, 0, len(seq)*int(k.RepeatCount))
	for i := uint16(0); i < max(k.RepeatCount, 1); i++ {
		out = append(out, seq...)
	}
	return out
}

// character encodes a typed character; control characters are Ctrl
// combinations (the console reports Ctrl+C as 0x03) and surrogate pairs
// arrive as two records, joined here.
func (r *Reader) character(c rune, alt, ctrl bool) []byte {
	switch {
	case c == 0:
		return nil
	case c < 0x20 || c == 0x7f:
		if alt {
			return []byte{'', byte(c)}
		}
		return []byte{byte(c)}
	case utf16.IsSurrogate(c):
		if r.surrogate != 0 {
			if full := utf16.DecodeRune(rune(r.surrogate), c); full != utf8.RuneError {
				r.surrogate = 0
				return r.character(full, alt, ctrl)
			}
			// Not a pair: the pending half is lost, the new one waits.
			r.surrogate = c
			return []byte("�")
		}
		r.surrogate = c
		return nil
	}
	var out []byte
	if r.surrogate != 0 {
		// A half that never met its pair.
		out = append(out, "�"...)
		r.surrogate = 0
	}
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], c)
	if alt {
		return append(append(out, ''), buf[:n]...)
	}
	return append(out, buf[:n]...)
}

// functionKey codes F1 to F12 the xterm way: ESC O P..S for F1 to F4,
// CSI 15~ and up for the rest, with the modifier as the second parameter.
func functionKey(vk uint16, mod int) []byte {
	i := int(vk - vkF1)
	if i < 4 {
		if mod == 1 {
			return []byte{'\x1b', 'O', "PQRS"[i]}
		}
		return []byte("\x1b[1;" + itoa(mod) + string("PQRS"[i]))
	}
	return []byte("\x1b[" + itoa([]int{15, 17, 18, 19, 20, 21, 23, 24}[i-4]) + tern(mod == 1, "", ";"+itoa(mod)) + "~")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func tern(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
