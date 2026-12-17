//go:build windows

package legacyconsole

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

// testOutput returns a reconnecting connection to the console's active
// buffer: right after the console is created or resized, conhost may report
// a broken connection for a moment, and the kit retries through a fresh
// handle (see conn.go); the tests use the same path.
func testOutput(t testing.TB) *conn {
	t.Helper()
	out, err := OpenOutput()
	if err != nil {
		t.Fatal(err)
	}
	c := newConn(out, func() (Handle, error) { return OpenOutput() })
	t.Cleanup(func() { c.close() })
	return c
}

// snapshot is everything Attach may touch, read back for comparison.
type snapshot struct {
	rows  []string
	attrs [][]uint16
	info  consoleScreenBufferInfo
	mode  uint32
	title string
}

func takeSnapshot(t testing.TB) snapshot {
	t.Helper()
	c := testOutput(t)
	var snap snapshot
	if err := c.do(func(h Handle) error {
		var err error
		if snap.rows, snap.attrs, err = h.readCells(); err != nil {
			return err
		}
		if snap.info, err = h.info(); err != nil {
			return err
		}
		if snap.mode, err = h.getMode(); err != nil {
			return err
		}
		snap.title, err = h.getTitle()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return snap
}

// prepareConsole sets the console up with known content: a buffer of its own
// (resizing the active buffer can break it in conhost, so a scenario gets a
// fresh one) with text and attributes on the first and last rows, a cursor,
// a text attribute, an output mode and a title, made active.
func prepareConsole(t testing.TB, bufW, bufH, winW, winH int) snapshot {
	t.Helper()
	scr, err := NewScreenBuffer()
	if err != nil {
		t.Fatal(err)
	}
	c := newConn(scr, nil)
	t.Cleanup(func() { c.close() })
	const fancy = 0x001e // yellow on blue
	if err := c.do(func(out Handle) error {
		if err := out.setSize(bufW, bufH); err != nil {
			return fmt.Errorf("buffer %dx%d: %w", bufW, bufH, err)
		}
		if err := out.setWindow(0, 0, winW-1, winH-1); err != nil {
			return fmt.Errorf("window %dx%d: %w", winW, winH, err)
		}
		if err := out.fillCells(0, 0, bufW*bufH, defaultFG); err != nil {
			return err
		}
		for _, l := range []struct {
			y    int
			text string
		}{{0, "Hello world"}, {bufH - 1, "bottom row"}} {
			cells := make([]consoleCharInfo, len(l.text))
			for i := 0; i < len(l.text); i++ {
				cells[i] = consoleCharInfo{Char: uint16(l.text[i]), Attributes: fancy}
			}
			if err := out.writeCells(0, l.y, cells); err != nil {
				return err
			}
		}
		if err := out.setCursor(3, 2); err != nil {
			return err
		}
		if err := out.setAttribute(fancy); err != nil {
			return err
		}
		if err := out.setMode(0x0003 | enableLVBGridWide); err != nil {
			return err
		}
		if err := out.setTitle("Before"); err != nil {
			return err
		}
		return out.activate()
	}); err != nil {
		t.Fatal(err)
	}
	return takeSnapshot(t)
}

// smallWindow shrinks the console window to its minimum so that private
// test buffers of any size are accepted (a buffer may not be smaller than
// the window). Only the window changes, never the active buffer.
func smallWindow(t testing.TB) {
	t.Helper()
	c := testOutput(t)
	if err := c.do(func(out Handle) error { return out.setWindow(0, 0, 0, 0) }); err != nil {
		t.Fatalf("shrink the console window: %v", err)
	}
}

func requireConsole(t testing.TB) {
	t.Helper()
	if err := ownConsole(); err != nil {
		t.Skipf("no console available: %v", err)
	}
}

func TestScreenSaveRestore(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		bufW, bufH, winW, winH int
	}{
		{"no scrollback", 30, 6, 30, 6},
		{"with scrollback", 30, 20, 30, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireConsole(t)
			before := prepareConsole(t, tc.bufW, tc.bufH, tc.winW, tc.winH)
			s, err := Attach()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Restore() })
			// Attached: the screen is the window, empty, at the origin.
			if w, h := s.Size(); w != tc.winW || h != tc.winH {
				t.Fatalf("screen %dx%d, want the window %dx%d", w, h, tc.winW, tc.winH)
			}
			info, err := s.Info()
			if err != nil {
				t.Fatal(err)
			}
			if int(info.Size.X) != tc.winW || int(info.Size.Y) != tc.winH {
				t.Fatalf("buffer %dx%d after Attach, want %dx%d", info.Size.X, info.Size.Y, tc.winW, tc.winH)
			}
			if info.CursorPosition != (coord{0, 0}) {
				t.Fatalf("cursor at %v after Attach, want the origin", info.CursorPosition)
			}
			rows, attrs, err := s.ReadCells()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				if r != repeat(" ", tc.winW) {
					t.Fatalf("screen not cleared: %q", r)
				}
			}
			for y := range attrs {
				for x := range attrs[y] {
					if attrs[y][x] != defaultFG {
						t.Fatalf("cell (%d,%d) still %#04x after Attach", x, y, attrs[y][x])
					}
				}
			}
			// The program draws and retitles.
			wr, err := s.Writer()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wr.Write([]byte("\x1b]0;During\x07\x1b[31;1mX")); err != nil {
				t.Fatal(err)
			}
			if title, _ := s.Title(); title != "During" {
				t.Fatalf("title %q during the program, want \"During\"", title)
			}
			if err := s.Restore(); err != nil {
				t.Fatal(err)
			}
			after := takeSnapshot(t)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("console after Restore differs\nbefore: size %dx%d window %v cursor %v attr %#04x mode %#04x title %q row0 %q last %q\nafter:  size %dx%d window %v cursor %v attr %#04x mode %#04x title %q row0 %q last %q",
					before.info.Size.X, before.info.Size.Y, before.info.Window, before.info.CursorPosition, before.info.Attributes, before.mode, before.title, before.rows[0], before.rows[len(before.rows)-1],
					after.info.Size.X, after.info.Size.Y, after.info.Window, after.info.CursorPosition, after.info.Attributes, after.mode, after.title, after.rows[0], after.rows[len(after.rows)-1])
			}
			if err := s.Restore(); err != ErrNotAttached {
				t.Fatalf("second Restore returned %v, want ErrNotAttached", err)
			}
		})
	}
}

func repeat(s string, n int) string {
	out := make([]byte, 0, n*len(s))
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}

func TestScreenSyncFollowsTheWindow(t *testing.T) {
	requireConsole(t)
	prepareConsole(t, 30, 6, 30, 6)
	s, err := Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Restore()
	c := testOutput(t)
	bufferSize := func() (w, h int) {
		t.Helper()
		if err := c.do(func(out Handle) error {
			info, err := out.info()
			w, h = int(info.Size.X), int(info.Size.Y)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return w, h
	}
	// The user shrinks the window: the console keeps the larger buffer.
	if err := c.do(func(out Handle) error { return out.setWindow(0, 0, 19, 3) }); err != nil {
		t.Fatal(err)
	}
	if w, h := bufferSize(); w != 30 || h != 6 {
		t.Fatalf("premise: shrinking the window changed the buffer to %dx%d", w, h)
	}
	if w, h, changed, err := s.Sync(); err != nil || w != 20 || h != 4 || !changed {
		t.Fatalf("Sync after shrink = %dx%d changed %v err %v, want 20x4 changed", w, h, changed, err)
	}
	if w, h := bufferSize(); w != 20 || h != 4 {
		t.Fatalf("buffer %dx%d after Sync, want 20x4", w, h)
	}
	if w, h, changed, err := s.Sync(); err != nil || w != 20 || h != 4 || changed {
		t.Fatalf("second Sync = %dx%d changed %v err %v, want no change", w, h, changed, err)
	}
	// The user grows the window. By API the buffer grows first (a drag makes
	// the console do it), then the window follows; Sync reports the new size.
	if err := c.do(func(out Handle) error {
		if err := out.setSize(25, 5); err != nil {
			return err
		}
		return out.setWindow(0, 0, 24, 4)
	}); err != nil {
		t.Fatal(err)
	}
	if w, h, changed, err := s.Sync(); err != nil || w != 25 || h != 5 || !changed {
		t.Fatalf("Sync after grow = %dx%d changed %v err %v, want 25x5 changed", w, h, changed, err)
	}
	if w, h := bufferSize(); w != 25 || h != 5 {
		t.Fatalf("buffer %dx%d after Sync, want 25x5", w, h)
	}
	// A buffer left larger than the window is trimmed to it.
	if err := c.do(func(out Handle) error { return out.setSize(40, 10) }); err != nil {
		t.Fatal(err)
	}
	// The size the program sees did not change: no repaint asked for.
	if w, h, changed, err := s.Sync(); err != nil || w != 25 || h != 5 || changed {
		t.Fatalf("Sync with an oversized buffer = %dx%d changed %v err %v, want 25x5 unchanged", w, h, changed, err)
	}
	if w, h := bufferSize(); w != 25 || h != 5 {
		t.Fatalf("buffer %dx%d after Sync, want 25x5", w, h)
	}
	if cw, ch := s.Size(); cw != 25 || ch != 5 {
		t.Fatalf("Screen.Size = %dx%d, want 25x5", cw, ch)
	}
}

func TestDetectAndOverride(t *testing.T) {
	requireConsole(t)
	c := testOutput(t)
	getModes := func() (outMode, inMode uint32) {
		t.Helper()
		in, err := OpenInput()
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if err := c.do(func(out Handle) error {
			var err error
			if outMode, err = out.getMode(); err != nil {
				return err
			}
			inMode, err = in.getMode()
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return outMode, inMode
	}
	outMode, inMode := getModes()
	vt := SupportsVT()
	if om, im := getModes(); om != outMode || im != inMode {
		t.Fatalf("SupportsVT left the modes at %#04x/%#04x, were %#04x/%#04x", om, im, outMode, inMode)
	}
	cases := map[string]Mode{
		"":       autodetect(vt),
		"auto":   autodetect(vt),
		" Auto ": autodetect(vt),
		"force":  ModeLegacy,
		"LEGACY": ModeLegacy,
		"1":      ModeLegacy,
		"on":     ModeLegacy,
		"true":   ModeLegacy,
		"off":    ModeModern,
		"never":  ModeModern,
		"0":      ModeModern,
		"modern": ModeModern,
	}
	for value, want := range cases {
		got := Detect(func(string) string { return value })
		if got != want {
			t.Errorf("Detect(%q) = %v, want %v", value, got, want)
		}
	}
}

func autodetect(vt bool) Mode {
	if vt {
		return ModeModern
	}
	return ModeLegacy
}

func TestIsBroken(t *testing.T) {
	if isBroken(errors.New("other")) || isBroken(fmt.Errorf("x: %w", syscall.Errno(87))) || isBroken(nil) {
		t.Fatal("only the pipe-not-connected error is a broken console")
	}
	if !isBroken(syscall.Errno(233)) || !isBroken(fmt.Errorf("Fill: %w", syscall.Errno(233))) {
		t.Fatal("ERROR_PIPE_NOT_CONNECTED (233), also wrapped, is a broken console")
	}
}

// treatClosedAsBroken lets a closed handle (ERROR_INVALID_HANDLE, 6) and a
// closed conn stand in for the broken buffer conhost produces only
// sometimes (ERROR_PIPE_NOT_CONNECTED, 233): the recovery paths are then
// driven deterministically.
func treatClosedAsBroken(t testing.TB) {
	t.Helper()
	previous := brokenCheck
	brokenCheck = func(err error) bool {
		return isBroken(err) || errors.Is(err, errConnClosed) || errors.Is(err, syscall.Errno(6))
	}
	t.Cleanup(func() { brokenCheck = previous })
}

// TestScreenReplacesItsBuffer: a Writer taken before the screen buffer is
// replaced writes into the new one afterwards.
func TestScreenReplacesItsBuffer(t *testing.T) {
	requireConsole(t)
	before := prepareConsole(t, 30, 6, 30, 6)
	s, err := Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Restore()
	wr, err := s.Writer()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.newScreenBuffer(); err != nil {
		t.Fatal(err)
	}
	if _, err := wr.Write([]byte("ok")); err != nil {
		t.Fatalf("the Writer taken before the replacement: %v", err)
	}
	rows, _, err := s.ReadCells()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rows[0], "ok") {
		t.Fatalf("row 0 = %q, want the text written into the new buffer", rows[0])
	}
	if err := s.Restore(); err != nil {
		t.Fatal(err)
	}
	if after := takeSnapshot(t); !reflect.DeepEqual(before, after) {
		t.Fatal("the user's console changed")
	}
}

// TestScreenSyncReplacesABrokenBuffer drives both recovery branches of
// Sync: a buffer already dead at the probe, and one that dies between the
// probe and the resize.
func TestScreenSyncReplacesABrokenBuffer(t *testing.T) {
	requireConsole(t)
	treatClosedAsBroken(t)
	for _, tc := range []struct {
		name   string
		break_ func(s *Screen)
		// The size after the recovery: the window read before the break
		// when the probe saw it, otherwise the last known screen size (the
		// window of a dead buffer cannot be read).
		wantW, wantH int
	}{
		{"dead at the probe", func(s *Screen) { s.conn.handle().Close() }, 30, 6},
		{"dead before the resize", func(s *Screen) {
			s.beforeResize = func() { s.conn.handle().Close() }
		}, 20, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := prepareConsole(t, 30, 6, 30, 6)
			s, err := Attach()
			if err != nil {
				t.Fatal(err)
			}
			defer s.Restore()
			// A window change waits for the Sync, so a repaint makes sense.
			if err := testOutput(t).do(func(out Handle) error { return out.setWindow(0, 0, 19, 3) }); err != nil {
				t.Fatal(err)
			}
			tc.break_(s)
			w, h, changed, err := s.Sync()
			if err != nil {
				t.Fatalf("Sync after the buffer broke: %v", err)
			}
			sw, sh := s.Size()
			if !changed || w != sw || h != sh || w != tc.wantW || h != tc.wantH {
				t.Fatalf("Sync after the buffer broke = %dx%d changed %v (screen %dx%d), want %dx%d and a repaint", w, h, changed, sw, sh, tc.wantW, tc.wantH)
			}
			info, err := s.Info()
			if err != nil {
				t.Fatalf("the new buffer does not answer: %v", err)
			}
			if int(info.Size.X) != tc.wantW || int(info.Size.Y) != tc.wantH {
				t.Fatalf("new buffer %dx%d, want %dx%d", info.Size.X, info.Size.Y, tc.wantW, tc.wantH)
			}
			wr, err := s.Writer()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wr.Write([]byte("ok")); err != nil {
				t.Fatalf("writing into the new buffer: %v", err)
			}
			rows, _, _ := s.ReadCells()
			if !strings.HasPrefix(rows[0], "ok") {
				t.Fatalf("row 0 = %q, want the text written into the new buffer", rows[0])
			}
			if err := s.Restore(); err != nil {
				t.Fatal(err)
			}
			if after := takeSnapshot(t); !reflect.DeepEqual(before, after) {
				t.Fatal("the user's console changed")
			}
		})
	}
}

// TestScreenSyncReplacesABufferConhostBreaks shrinks the active buffer the
// way conhost sometimes breaks it: when it does, Sync recovers with the
// real error; when it does not, the test is skipped (the deterministic
// twin above covers the recovery).
func TestScreenSyncReplacesABufferConhostBreaks(t *testing.T) {
	requireConsole(t)
	before := prepareConsole(t, 30, 20, 30, 6)
	s, err := Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Restore()
	raw := newConn(s.conn.handle(), nil)
	broke := false
	for i := 0; i < 40 && !broke; i++ {
		raw.do(func(h Handle) error {
			h.setSize(40, 10)
			return h.setSize(20, 4)
		})
		if err := raw.do(func(h Handle) error { _, err := h.info(); return err }); isBroken(err) {
			broke = true
		}
	}
	if !broke {
		t.Skip("the console did not break the buffer in 40 tries")
	}
	if _, _, changed, err := s.Sync(); err != nil || !changed {
		t.Fatalf("Sync after conhost broke the buffer = changed %v err %v, want a repaint", changed, err)
	}
	if err := s.Restore(); err != nil {
		t.Fatal(err)
	}
	if after := takeSnapshot(t); !reflect.DeepEqual(before, after) {
		t.Fatal("the user's console changed")
	}
}
