//go:build windows

package legacyconsole

import (
	"errors"
	"fmt"
	"strings"
)

// EnvVar overrides the detection: "force" (or "legacy", "1", "on") keeps
// the legacy backend even where VT modes work, "off" (or "never", "0",
// "modern") disables it. Unset or "auto" detects.
const EnvVar = "LEGACY_CONSOLE"

// Mode is the console backend a terminal program should take.
type Mode int

const (
	// ModeModern: the console accepts VT processing and VT input.
	ModeModern Mode = iota
	// ModeLegacy: it does not (Windows 7 and 8), the legacy backend is needed.
	ModeLegacy
)

func (m Mode) String() string {
	if m == ModeLegacy {
		return "legacy"
	}
	return "modern"
}

// Detect returns the backend for the console, honouring the override in
// the environment first. Without a console it reports ModeModern: there is
// nothing to translate.
func Detect(getenv func(string) string) Mode {
	switch strings.ToLower(strings.TrimSpace(getenv(EnvVar))) {
	case "force", "legacy", "1", "on", "true", "yes":
		return ModeLegacy
	case "off", "never", "0", "modern", "vt", "no":
		return ModeModern
	}
	if SupportsVT() {
		return ModeModern
	}
	return ModeLegacy
}

// SupportsVT reports whether the console accepts the VT processing and VT
// input flags: the two SetConsoleMode calls a VT terminal program makes on
// start. Both modes are restored.
func SupportsVT() bool {
	out, err := OpenOutput()
	if err != nil {
		return false
	}
	defer out.Close()
	in, err := OpenInput()
	if err != nil {
		return false
	}
	defer in.Close()
	outMode, err := out.getMode()
	if err != nil {
		return false
	}
	inMode, err := in.getMode()
	if err != nil {
		return false
	}
	okOut := out.setMode(outMode|enableVirtualTerminalProcessing) == nil
	okIn := in.setMode(inMode|enableVirtualTerminalInput) == nil
	out.setMode(outMode)
	in.setMode(inMode)
	return okOut && okIn
}

var ErrNotAttached = errors.New("legacyconsole: screen is not attached")

// savedScreen is what Restore needs to put the user's console back.
type savedScreen struct {
	window  smallRect
	cursor  coord
	attr    uint16
	outMode uint32
	title   string
}

// Screen is the alternate screen of the console: a screen buffer of its own,
// the size of the window, made active. The user's buffer is never written
// to or resized; Restore makes it active again and puts its window, cursor,
// attribute, mode and title back.
//
// The screen buffer is never the user's because shrinking the active
// buffer can destroy it in conhost (observed right after a console is
// created): a buffer of our own may be replaced at any time.
type Screen struct {
	conn     *conn // the screen buffer, reopened through CONOUT$ (it is active)
	orig     Handle
	saved    savedScreen
	w, h     int
	detached bool
	// beforeResize, when set, runs between Sync's liveness probe and the
	// resize: a seam for tests that break the buffer in between.
	beforeResize func()
}

// Attach saves what Restore needs of the user's console and switches to the
// alternate screen.
func Attach() (*Screen, error) {
	orig, err := OpenOutput()
	if err != nil {
		return nil, err
	}
	s := &Screen{orig: orig}
	// Phase one only reads the user's buffer.
	err = newConn(orig, nil).do(func(h Handle) error {
		info, err := h.info()
		if err != nil {
			return err
		}
		mode, err := h.getMode()
		if err != nil {
			return err
		}
		title, _ := h.getTitle()
		s.saved = savedScreen{window: info.Window, cursor: info.CursorPosition, attr: info.Attributes, outMode: mode, title: title}
		s.w, s.h = viewport(info)
		logf("attach: user buffer %dx%d window %v, screen %dx%d, orig handle %d", info.Size.X, info.Size.Y, info.Window, s.w, s.h, orig)
		return nil
	})
	if err != nil {
		logf("attach: reading the user's console failed: %v", err)
		orig.Close()
		return nil, err
	}
	// Phase two: the alternate screen, a buffer of our own, sized to the
	// window before it becomes active.
	err = s.newScreenBuffer()
	if err != nil {
		orig.Close()
		return nil, err
	}
	return s, nil
}

// newScreenBuffer creates the screen buffer of the current size and makes
// it active. It is what Attach starts with and what Sync falls back to when
// the console breaks the buffer it has.
func (s *Screen) newScreenBuffer() error {
	scr, err := NewScreenBuffer()
	if err != nil {
		return err
	}
	w, h := s.w, s.h
	err = newConn(scr, nil).do(func(hd Handle) error {
		if err := hd.setSize(w, h); err != nil {
			return fmt.Errorf("legacyconsole: size the screen to %dx%d: %w", w, h, err)
		}
		if err := hd.setWindow(0, 0, w-1, h-1); err != nil {
			return fmt.Errorf("legacyconsole: size the window to %dx%d: %w", w, h, err)
		}
		if err := hd.fillCells(0, 0, w*h, defaultFG); err != nil {
			return err
		}
		if err := hd.setMode(s.saved.outMode&^enableVirtualTerminalProcessing | enableLVBGridWide); err != nil {
			return err
		}
		// Underline needs the LVB flag; VT processing stays off so the
		// console never interprets anything itself.
		if err := hd.setCursor(0, 0); err != nil {
			return err
		}
		return hd.activate()
	})
	if err != nil {
		logf("screen: new screen buffer failed: %v", err)
		scr.Close()
		return err
	}
	logf("screen: new screen buffer %d %dx%d active", scr, w, h)
	reopen := func() (Handle, error) { return OpenOutput() }
	if s.conn == nil {
		s.conn = newConn(scr, reopen)
	} else {
		// The same conn, a new handle: every Writer holding it follows.
		s.conn.replace(scr, reopen)
	}
	return nil
}

// viewport is the window size, with the buffer size as the fallback for a
// headless console that reports no window.
func viewport(info consoleScreenBufferInfo) (w, h int) {
	w = int(info.Window.Right-info.Window.Left) + 1
	h = int(info.Window.Bottom-info.Window.Top) + 1
	if w < 2 || h < 2 {
		return int(info.Size.X), int(info.Size.Y)
	}
	return w, h
}

// Size returns the screen size.
func (s *Screen) Size() (width, height int) {
	return s.w, s.h
}

// Writer returns a Writer for the screen.
func (s *Screen) Writer() (*Writer, error) {
	if s.detached {
		return nil, ErrNotAttached
	}
	return NewConnWriter(s.conn)
}

// Info returns the current console screen buffer info.
func (s *Screen) Info() (info consoleScreenBufferInfo, err error) {
	if s.detached {
		return info, ErrNotAttached
	}
	err = s.conn.do(func(h Handle) error {
		var e error
		info, e = h.info()
		return e
	})
	return info, err
}

// ReadCells returns the screen's text rows and cell attributes.
func (s *Screen) ReadCells() (rows []string, attrs [][]uint16, err error) {
	if s.detached {
		return nil, nil, ErrNotAttached
	}
	err = s.conn.do(func(h Handle) error {
		var e error
		rows, attrs, e = h.readCells()
		return e
	})
	return rows, attrs, err
}

// Title returns the console title.
func (s *Screen) Title() (title string, err error) {
	if s.detached {
		return "", ErrNotAttached
	}
	err = s.conn.do(func(h Handle) error {
		var e error
		title, e = h.getTitle()
		return e
	})
	return title, err
}

// Sync keeps the screen buffer the size of the window after the user
// resized it, and reports the current size and whether it differs from the
// last Sync (the signal to repaint). A grown window already grew the buffer;
// a shrunk one leaves it larger until here. When the console has broken the
// buffer, a new one takes its place and a repaint is asked for.
func (s *Screen) Sync() (width, height int, changed bool, err error) {
	if s.detached {
		return 0, 0, false, ErrNotAttached
	}
	// The probe runs once: a broken buffer is replaced at once instead of
	// after the retry budget.
	var w, h int
	probe := s.conn.doOnce(func(hd Handle) error {
		info, err := hd.info()
		if err != nil {
			return err
		}
		w, h = viewport(info)
		if w == int(info.Size.X) && h == int(info.Size.Y) && w == s.w && h == s.h {
			return errInSync
		}
		return nil
	})
	if probe != nil {
		if errors.Is(probe, errInSync) {
			return w, h, false, nil
		}
		if !brokenCheck(probe) {
			return 0, 0, false, probe
		}
		return s.replaceBrokenBuffer()
	}
	if s.beforeResize != nil {
		s.beforeResize()
	}
	resize := s.conn.doOnce(func(hd Handle) error {
		if err := hd.setWindow(0, 0, w-1, h-1); err != nil {
			return fmt.Errorf("legacyconsole: move the console window: %w", err)
		}
		if err := hd.setSize(w, h); err != nil {
			return fmt.Errorf("legacyconsole: size the screen to %dx%d: %w", w, h, err)
		}
		return nil
	})
	if resize != nil {
		if !brokenCheck(resize) {
			return 0, 0, false, resize
		}
		s.w, s.h = w, h
		return s.replaceBrokenBuffer()
	}
	changed = w != s.w || h != s.h
	s.w, s.h = w, h
	return w, h, changed, nil
}

var errInSync = errors.New("legacyconsole: screen already in sync")

// replaceBrokenBuffer swaps the screen buffer for a new one, sizes it to
// the window as it is now (it may have changed while the old one was dead)
// and asks for a repaint.
func (s *Screen) replaceBrokenBuffer() (int, int, bool, error) {
	if err := s.newScreenBuffer(); err != nil {
		return 0, 0, false, err
	}
	err := s.conn.doOnce(func(hd Handle) error {
		info, err := hd.info()
		if err != nil {
			return err
		}
		w, h := viewport(info)
		if w == s.w && h == s.h {
			return nil
		}
		if err := hd.setWindow(0, 0, w-1, h-1); err != nil {
			return fmt.Errorf("legacyconsole: move the console window: %w", err)
		}
		if err := hd.setSize(w, h); err != nil {
			return fmt.Errorf("legacyconsole: size the screen to %dx%d: %w", w, h, err)
		}
		s.w, s.h = w, h
		return nil
	})
	if err != nil {
		return 0, 0, false, err
	}
	return s.w, s.h, true, nil
}

// Restore puts the user's console back: their buffer active again, with
// its window, cursor, attribute, mode and title as they were. The screen is
// detached.
func (s *Screen) Restore() error {
	if s.detached {
		return ErrNotAttached
	}
	s.detached = true
	sv := &s.saved
	err := newConn(s.orig, nil).do(func(h Handle) error {
		if err := h.activate(); err != nil {
			logf("restore: activating the user's buffer %d failed: %v", h, err)
			return err
		}
		if err := h.setWindow(int(sv.window.Left), int(sv.window.Top), int(sv.window.Right), int(sv.window.Bottom)); err != nil {
			return err
		}
		if err := h.setCursor(int(sv.cursor.X), int(sv.cursor.Y)); err != nil {
			return err
		}
		if err := h.setAttribute(sv.attr); err != nil {
			return err
		}
		if err := h.setMode(sv.outMode); err != nil {
			return err
		}
		if sv.title != "" {
			h.setTitle(sv.title)
		}
		return nil
	})
	s.conn.close()
	if closeErr := s.orig.Close(); err == nil {
		err = closeErr
	}
	logf("restore: done, err %v", err)
	return err
}
