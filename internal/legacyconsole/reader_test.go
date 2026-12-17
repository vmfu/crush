//go:build windows

package legacyconsole

import (
	"io"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	stShift  = uint32(shiftPressed)
	stCtrl   = uint32(leftCtrlPressed)
	stAlt    = uint32(leftAltPressed)
	stAltGr  = uint32(rightAltPressed | leftCtrlPressed)
	stExtend = uint32(enhancedKey)
)

func key(vk uint16, ch rune, state uint32) inputRecord {
	return keyRecord(true, vk, ch, state, 1)
}

func keyOf(rec inputRecord) keyEventRecord {
	return *(*keyEventRecord)(unsafe.Pointer(&rec.Event[0]))
}

func TestEncodeKeySequences(t *testing.T) {
	r := &Reader{}
	cases := []struct {
		name string
		rec  inputRecord
		want string
	}{
		{"letter a", key('A', 'a', 0), "a"},
		{"shift+letter", key('A', 'A', stShift), "A"},
		{"Cyrillic", key(0, 'я', 0), "я"},
		{"enter", key(vkReturn, '\r', 0), "\r"},
		{"ctrl+enter", key(vkReturn, '\n', stCtrl), "\n"},
		{"alt+enter", key(vkReturn, '\r', stAlt), "\x1b\r"},
		{"tab", key(vkTab, '\t', 0), "\t"},
		{"shift+tab", key(vkTab, '\t', stShift), "\x1b[Z"},
		{"ctrl+tab", key(vkTab, '\t', stCtrl), ""},
		{"backspace", key(vkBack, '\b', 0), "\x7f"},
		{"ctrl+backspace", key(vkBack, '\b', stCtrl), "\x08"},
		{"escape", key(vkEscape, '\x1b', 0), "\x1b"},
		{"up", key(vkUp, 0, stExtend), "\x1b[A"},
		{"down", key(vkDown, 0, stExtend), "\x1b[B"},
		{"right", key(vkRight, 0, stExtend), "\x1b[C"},
		{"left", key(vkLeft, 0, stExtend), "\x1b[D"},
		{"shift+up", key(vkUp, 0, stExtend|stShift), "\x1b[1;2A"},
		{"ctrl+right", key(vkRight, 0, stExtend|stCtrl), "\x1b[1;5C"},
		{"ctrl+shift+left", key(vkLeft, 0, stExtend|stCtrl|stShift), "\x1b[1;6D"},
		{"home", key(vkHome, 0, stExtend), "\x1b[H"},
		{"end", key(vkEnd, 0, stExtend), "\x1b[F"},
		{"ctrl+home", key(vkHome, 0, stExtend|stCtrl), "\x1b[1;5H"},
		{"insert", key(vkInsert, 0, stExtend), "\x1b[2~"},
		{"delete", key(vkDelete, 0, stExtend), "\x1b[3~"},
		{"shift+delete", key(vkDelete, 0, stExtend|stShift), "\x1b[3;2~"},
		{"page up", key(vkPrior, 0, stExtend), "\x1b[5~"},
		{"page down", key(vkNext, 0, stExtend), "\x1b[6~"},
		{"F1", key(vkF1, 0, 0), "\x1bOP"},
		{"F4", key(vkF1+3, 0, 0), "\x1bOS"},
		{"ctrl+F2", key(vkF1+1, 0, stCtrl), "\x1b[1;5Q"},
		{"F5", key(vkF1+4, 0, 0), "\x1b[15~"},
		{"F12", key(vkF12, 0, 0), "\x1b[24~"},
		{"shift+F5", key(vkF1+4, 0, stShift), "\x1b[15;2~"},
		{"ctrl+c", key('C', 0x03, stCtrl), "\x03"},
		{"ctrl+d", key('D', 0x04, stCtrl), "\x04"},
		{"ctrl+a", key('A', 0x01, stCtrl), "\x01"},
		{"ctrl+z", key('Z', 0x1a, stCtrl), "\x1a"},
		{"alt+g", key('G', 'g', stAlt), "\x1bg"},
		{"alt+shift+g", key('G', 'G', stAlt|stShift), "\x1bG"},
		{"alt+ctrl+d", key('D', 0x04, stAlt|stCtrl), "\x1b\x04"},
		{"AltGr+e", key('E', 'é', stAltGr), "é"},
		{"ctrl+space", key(vkSpace, ' ', stCtrl), "\x00"},
		{"space", key(vkSpace, ' ', 0), " "},
		{"ctrl+break", key(vkCancel, 0x03, stCtrl), "\x03"},
		{"shift alone", key(vkShift, 0, stShift), ""},
		{"left windows key", key(vkLWin, 0, 0), ""},
		{"key up", keyRecord(false, 'A', 'a', 0, 1), ""},
		{"repeat 3", keyRecord(true, 'B', 'b', 0, 3), "bbb"},
		{"dead key (no character)", key(0, 0, 0), ""},
	}
	for _, c := range cases {
		if got := string(r.encodeKey(keyOf(c.rec))); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	r = &Reader{}
	// A supplementary character arrives as two records.
	hi, lo := utf16.EncodeRune('😀')
	r.encodeKey(keyOf(key(0, rune(hi), 0)))
	if got := string(r.encodeKey(keyOf(key(0, rune(lo), 0)))); got != "😀" {
		t.Errorf("surrogate pair: got %q, want the emoji", got)
	}
	// A half that never meets its pair becomes the replacement character.
	r = &Reader{}
	r.encodeKey(keyOf(key(0, rune(hi), 0)))
	if got := string(r.encodeKey(keyOf(key('A', 'a', 0)))); got != "\uFFFDa" {
		t.Errorf("lone surrogate: got %q, want replacement char then a", got)
	}
}

// collect reads want bytes from r, failing the test if they do not arrive
// in time.
func collect(t *testing.T, r *Reader, want int) []byte {
	t.Helper()
	type result struct {
		buf []byte
		err error
	}
	res := make(chan result, 1)
	go func() {
		var buf []byte
		b := make([]byte, 256)
		for len(buf) < want {
			n, err := r.Read(b)
			buf = append(buf, b[:n]...)
			if err != nil {
				res <- result{buf, err}
				return
			}
		}
		res <- result{buf, nil}
	}()
	select {
	case got := <-res:
		if got.err != nil {
			t.Fatalf("read ended with %v after %q", got.err, got.buf)
		}
		return got.buf
	case <-time.After(5 * time.Second):
		t.Fatalf("no input arrived within 5s")
		return nil
	}
}

func TestReaderConsoleInput(t *testing.T) {
	if err := ownConsole(); err != nil {
		t.Skipf("no console available: %v", err)
	}
	r, err := OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	mode, err := r.h.getMode()
	if err != nil {
		t.Fatal(err)
	}
	if mode&(enableLineInput|enableEchoInput|enableProcessedInput) != 0 || mode&enableWindowInput == 0 {
		t.Fatalf("input mode %#04x: line, echo or processed input still on, or window input off", mode)
	}

	// Records go into the console input buffer the way a key press does.
	in, err := OpenInput()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	hi, lo := utf16.EncodeRune('😀')
	records := []inputRecord{
		key('A', 'a', 0),
		key(vkReturn, '\r', 0),
		key(vkUp, 0, stExtend),
		key('G', 'g', stAlt),
		sizeRecord(),
		keyRecord(true, 'B', 'b', 0, 3),
		key(vkDelete, 0, stExtend),
		key(0, rune(hi), 0),
		key(0, rune(lo), 0),
		keyRecord(false, 'C', 'c', 0, 1), // key up: nothing
	}
	if err := in.writeRecords(records); err != nil {
		t.Fatal(err)
	}
	want := "a\r\x1b[A\x1bgbbb\x1b[3~😀"
	if got := string(collect(t, r, len(want))); got != want {
		t.Fatalf("decoded %q, want %q", got, want)
	}
	select {
	case <-r.SizeChanges():
	case <-time.After(2 * time.Second):
		t.Fatal("the size event did not arrive")
	}
}

func TestReaderCloseUnblocksRead(t *testing.T) {
	if err := ownConsole(); err != nil {
		t.Skipf("no console available: %v", err)
	}
	before, err := OpenInput()
	if err != nil {
		t.Fatal(err)
	}
	prevMode, err := before.getMode()
	before.Close()
	if err != nil {
		t.Fatal(err)
	}
	r, err := OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		b := make([]byte, 8)
		_, err := r.Read(b)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != io.EOF {
			t.Fatalf("Read returned %v after Close, want io.EOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Read is still blocked after Close")
	}
	after, err := OpenInput()
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	mode, err := after.getMode()
	if err != nil {
		t.Fatal(err)
	}
	if mode != prevMode {
		t.Fatalf("input mode %#04x after Close, want the previous %#04x", mode, prevMode)
	}
}
