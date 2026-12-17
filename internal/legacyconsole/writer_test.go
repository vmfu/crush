//go:build windows

package legacyconsole

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
)

var (
	testConsoleOnce sync.Once
	testConsoleErr  error
	testWindow      [2]int
)

// ownConsole gives the test process a console of its own with the smallest
// window the console accepts, so that private screen buffers of the sizes the
// tests use are accepted (a buffer may not be smaller than the window). The
// console of the harness is released first; the new window is hidden.
func ownConsole() error {
	testConsoleOnce.Do(func() {
		procFreeConsole.Call()
		if r, _, err := procAllocConsole.Call(); r == 0 {
			testConsoleErr = fmt.Errorf("AllocConsole: %w", err)
			return
		}
		if w, _, _ := procGetConsoleWindow.Call(); w != 0 {
			procShowWindow.Call(w, 0) // SW_HIDE
		}
		out, err := OpenOutput()
		if err != nil {
			testConsoleErr = err
			return
		}
		defer out.Close()
		shrunk := false
		for _, r := range [][4]int{{0, 0, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}, {0, 0, 4, 0}, {0, 0, 9, 4}} {
			if err := out.setWindow(r[0], r[1], r[2], r[3]); err == nil {
				shrunk = true
				break
			}
		}
		if !shrunk {
			testConsoleErr = errors.New("shrink the console window")
			return
		}
		if err := out.setSize(40, 10); err != nil {
			testConsoleErr = fmt.Errorf("size the active buffer: %w", err)
		}
		if info, err := out.info(); err == nil {
			testWindow = [2]int{int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1}
		}
	})
	return testConsoleErr
}

// testBuffer returns a private screen buffer of the given size, cleared to
// the default attribute. Without a console the test is skipped, not passed.
func testBuffer(t testing.TB, width, height int) Handle {
	t.Helper()
	if err := ownConsole(); err != nil {
		t.Skipf("no console available: %v", err)
	}
	smallWindow(t)
	h, err := NewScreenBuffer()
	if err != nil {
		t.Skipf("no console available: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	if err := h.setSize(width, height); err != nil {
		t.Skipf("cannot size the test buffer %dx%d (window %dx%d): %v", width, height, testWindow[0], testWindow[1], err)
	}
	if err := h.fillCells(0, 0, width*height, defaultFG); err != nil {
		t.Skipf("cannot clear the test buffer: %v", err)
	}
	if err := h.setCursor(0, 0); err != nil {
		t.Skipf("cannot position the cursor: %v", err)
	}
	return h
}

func trimRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.TrimRight(strings.ReplaceAll(r, "\x00", " "), " ")
	}
	return out
}

func expectRows(t testing.TB, h Handle, want ...string) {
	t.Helper()
	rows, _, err := h.readCells()
	if err != nil {
		t.Fatal(err)
	}
	got := trimRows(rows)
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("row %d = %q, want %q\nscreen after the write:\n%s", i, got[i], w, strings.Join(got, "\n"))
		}
	}
	for i := len(want); i < len(got); i++ {
		if got[i] != "" {
			t.Fatalf("row %d = %q, want it empty\nscreen after the write:\n%s", i, got[i], strings.Join(got, "\n"))
		}
	}
}

func expectAttr(t testing.TB, h Handle, x, y int, want uint16) {
	t.Helper()
	_, attrs, err := h.readCells()
	if err != nil {
		t.Fatal(err)
	}
	if attrs[y][x] != want {
		t.Fatalf("cell (%d,%d) attribute %#04x, want %#04x", x, y, attrs[y][x], want)
	}
}

func expectConsoleCursor(t testing.TB, h Handle, x, y int) {
	t.Helper()
	info, err := h.info()
	if err != nil {
		t.Fatal(err)
	}
	if int(info.CursorPosition.X) != x || int(info.CursorPosition.Y) != y {
		t.Fatalf("console cursor at (%d,%d), want (%d,%d)", info.CursorPosition.X, info.CursorPosition.Y, x, y)
	}
}

func newTestWriter(t testing.TB, h Handle) *Writer {
	t.Helper()
	wr, err := NewWriter(h)
	if err != nil {
		t.Fatal(err)
	}
	return wr
}

func write(t testing.TB, wr *Writer, s string) {
	t.Helper()
	if _, err := wr.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
}

func TestStyledFrame(t *testing.T) {
	h := testBuffer(t, 40, 10)
	wr := newTestWriter(t, h)
	write(t, wr, "abc\x1b[31;1mRED\x1b[0m\r\n\x1b[7mREV\x1b[27m plain\r\n\x1b[44mtail")
	expectRows(t, h, "abcRED", "REV plain", "tail")
	expectAttr(t, h, 0, 0, 0x0007)
	expectAttr(t, h, 3, 0, fgRed|fgIntensity)
	expectAttr(t, h, 5, 0, fgRed|fgIntensity)
	expectAttr(t, h, 0, 1, 0x0070) // reverse: black on white
	expectAttr(t, h, 3, 1, 0x0007)
	expectAttr(t, h, 0, 2, 0x0017) // blue background (xterm 4 is blue)
	if x, y := wr.Cursor(); x != 4 || y != 2 {
		t.Fatalf("cursor at (%d,%d), want (4,2)", x, y)
	}
	expectConsoleCursor(t, h, 4, 2)
}

func TestPendingWrapKeepsLastCell(t *testing.T) {
	h := testBuffer(t, 20, 3)
	wr := newTestWriter(t, h)
	write(t, wr, "01234567890123456789")
	// A full line: the cursor is logically past the end, the last cell intact.
	write(t, wr, "\x1b[K")
	expectRows(t, h, "01234567890123456789")
	if x, _ := wr.Cursor(); x != 20 {
		t.Fatalf("cursor x = %d, want 20 (wrap pending)", x)
	}
	// Erase to the end of line in the pending state must not eat the last cell;
	// the next printable character starts the next line.
	write(t, wr, "x")
	expectRows(t, h, "01234567890123456789", "x")
	// Cursor movement clears the pending state.
	write(t, wr, "\x1b[1;20H\x1b[K")
	expectRows(t, h, "0123456789012345678", "x")
}

func TestEraseScrollAndLines(t *testing.T) {
	h := testBuffer(t, 20, 5)
	wr := newTestWriter(t, h)
	write(t, wr, "L1\r\nL2\r\nL3\r\nL4\r\nL5")
	expectConsoleCursor(t, h, 2, 4)
	write(t, wr, "\n") // line feed on the last row scrolls the screen
	expectRows(t, h, "L2", "L3", "L4", "L5")
	write(t, wr, "\x1b[1;3H\x1b[K")
	expectRows(t, h, "L2", "L3", "L4", "L5")
	write(t, wr, "\x1b[2;1H\x1b[L") // insert one line at row 2
	expectRows(t, h, "L2", "", "L3", "L4", "L5")
	write(t, wr, "\x1b[2M") // delete two lines at row 2
	expectRows(t, h, "L2", "L4", "L5")
	write(t, wr, "\x1b[2J")
	expectRows(t, h)
	write(t, wr, "\x1bHx\x1bMy") // reverse index (ESC M) on the top row scrolls down; the column stays
	expectRows(t, h, " y", "x")
	write(t, wr, "\x1b[3;1Habcdef\x1b[3;2H\x1b[2P") // delete two characters at column 2: b and c
	expectRows(t, h, " y", "x", "adef")
	write(t, wr, "\x1b[3;1H\x1b[2@") // insert two blanks at column 1
	expectRows(t, h, " y", "x", "  adef")
	write(t, wr, "\x1b[3;5H\x1b[2X") // erase two characters at column 5: e and f
	expectRows(t, h, " y", "x", "  ad")
	write(t, wr, "\x1b[1J") // erase from the start of the screen to the cursor (column 5)
	expectRows(t, h, "", "", "")
}

func TestScrollRegion(t *testing.T) {
	h := testBuffer(t, 20, 6)
	wr := newTestWriter(t, h)
	write(t, wr, "a\r\nb\r\nc\r\nd\r\ne\r\nf")
	write(t, wr, "\x1b[2;5r")     // rows 2 to 5 (0-based 1 to 4)
	write(t, wr, "\x1b[5;1H\n\n") // two line feeds on the bottom margin scroll the region only
	expectRows(t, h, "a", "d", "e", "", "", "f")
	write(t, wr, "\x1b[2;1H\x1b[2T") // scroll the region down by two
	expectRows(t, h, "a", "", "", "d", "e", "f")
	write(t, wr, "\x1b[?7l")                      // autowrap off
	write(t, wr, "\x1b[6;2H0123456789ABCDEFGHIJ") // after "f": with autowrap off the last column is overwritten
	expectRows(t, h, "a", "", "", "d", "e", "f0123456789ABCDEFGHJ")
}

func TestUnicodeWideAndSplitRunes(t *testing.T) {
	h := testBuffer(t, 30, 4)
	wr := newTestWriter(t, h)
	// A rune split across two Write calls must come out whole.
	write(t, wr, "При")
	write(t, wr, "вет")
	write(t, wr, " 世界")
	rows, _, err := h.readCells()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rows[0], "Привет 世") {
		t.Fatalf("row 0 = %q, want it to start with Привет 世", rows[0])
	}
	if x, y := wr.Cursor(); x != 11 || y != 0 {
		t.Fatalf("cursor at (%d,%d), want (11,0): six Cyrillic letters, a space, two wide chars", x, y)
	}
	expectConsoleCursor(t, h, 11, 0)
}

func TestColours(t *testing.T) {
	h := testBuffer(t, 40, 2)
	wr := newTestWriter(t, h)
	cases := []struct {
		seq  string
		attr uint16
	}{
		{"\x1b[31m", fgRed},
		{"\x1b[91m", fgRed | fgIntensity},
		{"\x1b[1;32m", fgGreen | fgIntensity},
		{"\x1b[38;5;1m", fgRed},
		{"\x1b[38;5;9m", fgRed | fgIntensity},
		{"\x1b[38;2;0;255;0m", fgGreen},
		{"\x1b[48;5;236m", 0x0087}, // dark grey background, default foreground
		{"\x1b[44;93m", 0x001e},    // blue background, bright yellow foreground
		{"\x1b[4;24m", 0x0007},     // underline set and reset
		{"\x1b[21;4m", 0x8007},     // double underline counts as underline
		{"\x1b[7;31m", 0x0040},     // reverse red: red background, black foreground
		{"\x1b[2;37m", 0x0007},     // dim white stays plain white
		{"\x1b[1;2;37m", 0x0007},   // bold and dim cancel out on the intensity bit
	}
	for i, c := range cases {
		write(t, wr, "\x1b[0m"+c.seq+"x")
		expectAttr(t, h, i, 0, c.attr)
	}
	write(t, wr, "\x1b[0m")
}

func TestModesAndOsc(t *testing.T) {
	h := testBuffer(t, 20, 3)
	wr := newTestWriter(t, h)
	write(t, wr, "\x1b]0;Title With Space\x07\x1b]0;Second\x1b\\")
	write(t, wr, "\x1b[?25l\x1b[?25h\x1b[?2004h\x1b[?1000h\x1b[>4;2m\x1b[=1;2u\x1b(B")
	write(t, wr, "ok\x1b[?1049h")
	expectRows(t, h)
	write(t, wr, "after")
	expectRows(t, h, "after")
	// Device control strings end at ESC backslash or BEL and print nothing.
	write(t, wr, "\x1b[2J\x1b[HX\x1bP1;2|Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\Y\x1b_X_ignored\x07Z")
	expectRows(t, h, "XYZ")
}

func TestReplayBubbleTeaFrames(t *testing.T) {
	data, err := os.ReadFile("testdata/bubbletea-v2.2.0-frames.bin")
	if err != nil {
		t.Fatal(err)
	}
	h := testBuffer(t, 40, 14)
	wr := newTestWriter(t, h)
	if n, err := wr.Write(data); err != nil {
		t.Fatalf("write stopped after %d of %d bytes: %v", n, len(data), err)
	}
	rows, attrs, err := h.readCells()
	if err != nil {
		t.Fatal(err)
	}
	got := trimRows(rows)
	// The last view has 22 lines on a 14-row screen, so it scrolled eight
	// times: the top row is the "rgb" run after "line 2", and the closing
	// ESC[J erased "plain" from the last row.
	want := []string{
		"rgb",
		"line 3",
		"green yyy",
		"rgb",
		"line 4",
		"green yyyy",
		"rgb",
		"╭─────────────╮",
		"│             │",
		"│  Box xxxxx  │",
		"│             │",
		"╰─────────────╯",
		"done",
		"",
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("row %d = %q, want %q\nscreen:\n%s", i, got[i], w, strings.Join(got, "\n"))
		}
	}
	// "rgb" is true colour (255,136,0) on (16,32,48): the nearest console
	// colours are yellow on black.
	expectAttr(t, h, 0, 0, fgRed|fgGreen)
	// "line 3": red, underline, reverse = red background, black foreground, underline flag.
	expectAttr(t, h, 0, 1, 0x0040|lvbUnderline)
	// "3" after it: red, underline, reverse again = red background, black foreground, underline.
	expectAttr(t, h, 5, 1, 0x0040|lvbUnderline)
	// "green yyy": xterm green.
	expectAttr(t, h, 0, 2, fgGreen)
	// The box padding: 256-colour 236 (dark grey) background, default foreground.
	expectAttr(t, h, 1, 8, 0x0087)
	// "Box xxxxx": 256-colour 212 (215,95,175) is nearest to console white, bold, on the dark grey background.
	expectAttr(t, h, 3, 9, 0x008f)
	// "done": bold = intensity.
	expectAttr(t, h, 0, 12, 0x000f)
	if attrs[0][0] == 0 || attrs[12][0]&fgIntensity == 0 {
		t.Fatalf("attributes lost: rgb cell %#04x, done cell %#04x", attrs[0][0], attrs[12][0])
	}
}

// TestProcsResolve: every kernel32 function the package uses must exist by
// name; a misspelled one would otherwise panic deep inside a write.
func TestProcsResolve(t *testing.T) {
	procs := map[string]*syscall.LazyProc{
		"CreateConsoleScreenBuffer":     procCreateConsoleScreenBuffer,
		"GetConsoleScreenBufferInfo":    procGetConsoleScreenBufferInfo,
		"SetConsoleScreenBufferSize":    procSetConsoleScreenBufferSize,
		"SetConsoleCursorPosition":      procSetConsoleCursorPosition,
		"GetConsoleCursorInfo":          procGetConsoleCursorInfo,
		"SetConsoleCursorInfo":          procSetConsoleCursorInfo,
		"SetConsoleTextAttribute":       procSetConsoleTextAttribute,
		"WriteConsoleW":                 procWriteConsoleW,
		"WriteConsoleOutputW":           procWriteConsoleOutputW,
		"FillConsoleOutputCharacterW":   procFillConsoleOutputCharacterW,
		"FillConsoleOutputAttribute":    procFillConsoleOutputAttribute,
		"ScrollConsoleScreenBufferW":    procScrollConsoleScreenBufferW,
		"ReadConsoleOutputCharacterW":   procReadConsoleOutputCharacterW,
		"ReadConsoleOutputAttribute":    procReadConsoleOutputAttribute,
		"SetConsoleTitleW":              procSetConsoleTitleW,
		"GetConsoleMode":                procGetConsoleMode,
		"SetConsoleMode":                procSetConsoleMode,
		"ReadConsoleInputW":             procReadConsoleInputW,
		"WriteConsoleInputW":            procWriteConsoleInputW,
		"GetNumberOfConsoleInputEvents": procGetNumberOfConsoleInputEvents,
		"WaitForSingleObject":           procWaitForSingleObject,
		"SetConsoleWindowInfo":          procSetConsoleWindowInfo,
		"GetConsoleWindow":              procGetConsoleWindow,
		"FreeConsole":                   procFreeConsole,
		"AllocConsole":                  procAllocConsole,
		"CloseHandle":                   procCloseHandle,
		"SetConsoleActiveScreenBuffer":  procSetActiveScreenBuffer,
		"GetConsoleTitleW":              procGetConsoleTitleW,
		"ReadConsoleOutputW":            procReadConsoleOutputW,
	}
	for name, p := range procs {
		if err := p.Find(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
