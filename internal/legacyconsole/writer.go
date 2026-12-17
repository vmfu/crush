//go:build windows

package legacyconsole

import (
	"errors"
	"sync"
	"unicode/utf8"
)

var errInvalidBufferSize = errors.New("console screen buffer has an invalid size")

const (
	defaultFG uint16 = 7 // the console's white
	defaultBG uint16 = 0
)

type parseState int

const (
	stText parseState = iota
	stEsc
	stCsi
	stOsc
	stOscEsc
	stString    // DCS, SOS, PM, APC: skipped until ST
	stStringEsc // ESC seen inside a control string
	stCharset
)

// cursorState is the part of the terminal state DECSC saves.
type cursorState struct {
	x, y                          int
	fg, bg                        uint16
	bold, dim, underline, reverse bool
}

// attr renders the state as a Win32 cell attribute. Reverse is applied by
// swapping the colours (the console's reverse flag needs a mode Windows 7
// may refuse), underline uses the LVB flag.
func (s cursorState) attr() uint16 {
	fg, bg := s.fg, s.bg
	if s.bold {
		fg |= fgIntensity
	}
	if s.dim {
		fg &^= fgIntensity
	}
	if s.reverse {
		fg, bg = bg, fg
	}
	a := bg<<4 | fg&0x0f
	if s.underline {
		a |= lvbUnderline
	}
	return a
}

// Writer translates ANSI output into console API calls on a screen buffer.
type Writer struct {
	mu       sync.Mutex
	conn     *conn
	width    int
	height   int
	x, y     int // cursor, 0-based; x may equal width while a wrap is pending
	pending  bool
	cur      cursorState
	wrap     bool
	top      int // scroll region, 0-based, inclusive
	bottom   int
	saved    cursorState
	lastAttr uint16
	attrSet  bool
	gen      uint64 // conn generation the attribute was set in
	err      error

	state     parseState
	csiParams []byte
	csiPrefix byte
	osc       []byte
	runeBuf   []byte
}

// NewWriter returns a Writer for the screen buffer h.
func NewWriter(h Handle) (*Writer, error) {
	return NewConnWriter(newConn(h, nil))
}

// NewConnWriter returns a Writer that talks to the console through c, which
// may replace its handle when the console's connection breaks.
func NewConnWriter(c *conn) (*Writer, error) {
	wr := &Writer{conn: c, cur: cursorState{fg: defaultFG}, saved: cursorState{fg: defaultFG}, wrap: true}
	if err := wr.refreshSize(); err != nil {
		return nil, err
	}
	wr.top, wr.bottom = 0, wr.height-1
	// Text continues where the console's cursor is: the origin of a fresh
	// alternate screen, the prompt position on the user's own buffer.
	if info, err := wr.info(); err == nil {
		wr.x, wr.y = clamp(int(info.CursorPosition.X), 0, wr.width), clamp(int(info.CursorPosition.Y), 0, wr.height-1)
	}
	return wr, nil
}

// Size returns the current width and height of the buffer.
func (wr *Writer) Size() (width, height int) {
	return wr.width, wr.height
}

// Cursor returns the logical cursor position; x may equal width while a
// wrap is pending.
func (wr *Writer) Cursor() (x, y int) {
	return wr.x, wr.y
}

func (wr *Writer) refreshSize() error {
	info, err := wr.info()
	if err != nil {
		return err
	}
	w, hgt := int(info.Size.X), int(info.Size.Y)
	if w <= 0 || hgt <= 0 {
		return errInvalidBufferSize
	}
	if w != wr.width || hgt != wr.height {
		wr.width, wr.height = w, hgt
		if wr.x > w {
			wr.x = w
		}
		if wr.y > hgt-1 {
			wr.y = hgt - 1
		}
		if wr.top >= wr.bottom || wr.bottom > hgt-1 {
			wr.top, wr.bottom = 0, hgt-1
		}
	}
	return nil
}

// Write translates p. On an error the number of bytes consumed so far is
// returned; the console state is whatever was applied before the error.
func (wr *Writer) Write(p []byte) (n int, err error) {
	if logFile != nil && tracing() {
		logf("write %d bytes on handle %d: %s", len(p), wr.conn.handle(), escape(p))
	}
	wr.mu.Lock()
	defer wr.mu.Unlock()
	if err := wr.refreshSize(); err != nil {
		return 0, err
	}
	for n < len(p) {
		c := p[n]
		switch wr.state {
		case stText:
			switch {
			case c == 0x1b:
				wr.state = stEsc
			case c == '\r':
				wr.x = 0
				wr.pending = false
			case c == '\n':
				wr.lineFeed()
			case c == '\b':
				if wr.x > 0 {
					wr.x--
				}
				wr.pending = false
			case c == '\t':
				wr.tab()
			case c < 0x20 || c == 0x7f:
				// other control bytes: ignored
			default:
				start := n
				for n < len(p) && p[n] >= 0x20 && p[n] != 0x7f {
					n++
				}
				if err := wr.writeText(p[start:n]); err != nil {
					return start, err
				}
				continue
			}
		case stEsc:
			wr.escape(c)
		case stCsi:
			wr.csiByte(c)
		case stOsc:
			switch c {
			case 0x07:
				wr.runOsc()
				wr.state = stText
			case 0x1b:
				wr.state = stOscEsc
			default:
				wr.osc = append(wr.osc, c)
			}
		case stOscEsc:
			if c == '\\' {
				wr.runOsc()
				wr.state = stText
			} else {
				wr.escape(c)
			}
		case stString:
			switch c {
			case 0x1b:
				wr.state = stStringEsc
			case 0x07:
				wr.state = stText
			}
		case stStringEsc:
			if c == '\\' || c == 0x07 {
				wr.state = stText
			} else if c != 0x1b {
				wr.state = stString
			}
		case stCharset:
			wr.state = stText
		}
		n++
	}
	wr.err = wr.setCursor(min(wr.x, wr.width-1), wr.y)
	return n, wr.err
}

func (wr *Writer) escape(c byte) {
	wr.state = stText
	switch c {
	case '[':
		wr.state = stCsi
		wr.csiParams = wr.csiParams[:0]
		wr.csiPrefix = 0
		return
	case ']':
		wr.state = stOsc
		wr.osc = wr.osc[:0]
		return
	case '(', ')', '*', '+':
		wr.state = stCharset
		return
	case 'P', 'X', '^', '_':
		// Device control strings (graphics queries and the like): skipped.
		wr.state = stString
		return
	case '7':
		wr.saveCursor()
	case '8':
		wr.restoreCursor()
	case 'D':
		wr.lineFeed()
	case 'E':
		wr.x = 0
		wr.lineFeed()
	case 'M':
		wr.reverseIndex()
	case 'c':
		wr.reset()
	case '=', '>', 'H':
		// keypad modes, tab set: nothing to do
	}
	wr.pending = false
}

func (wr *Writer) csiByte(c byte) {
	switch {
	case c >= 0x40 && c <= 0x7e:
		wr.state = stText
		wr.dispatch(c)
	case c >= 0x30 && c <= 0x3f:
		if len(wr.csiParams) == 0 && wr.csiPrefix == 0 && c >= 0x3c {
			wr.csiPrefix = c
		} else {
			wr.csiParams = append(wr.csiParams, c)
		}
	case c >= 0x20 && c <= 0x2f:
		// intermediate bytes: the sequence is ignored as a whole
		if wr.csiPrefix == 0 {
			wr.csiPrefix = c
		}
	case c == 0x1b:
		wr.state = stEsc
	}
}

func (wr *Writer) dispatch(final byte) {
	if wr.csiPrefix == '?' {
		if final == 'h' || final == 'l' {
			wr.privateModes(parseParams(wr.csiParams), final == 'h')
		}
		return
	}
	if wr.csiPrefix != 0 {
		return
	}
	params := parseParams(wr.csiParams)
	if final == 'm' {
		wr.sgr(params)
		return
	}
	wr.pending = false
	mode := 0
	if len(params) > 0 {
		mode = params[0]
	}
	n := param(params, 0, 1)
	switch final {
	case 'H', 'f':
		wr.moveTo(param(params, 1, 1)-1, param(params, 0, 1)-1)
	case 'A':
		wr.moveTo(wr.x, wr.y-n)
	case 'B', 'e':
		wr.moveTo(wr.x, wr.y+n)
	case 'C', 'a':
		wr.moveTo(wr.x+n, wr.y)
	case 'D':
		wr.moveTo(wr.x-n, wr.y)
	case 'E':
		wr.moveTo(wr.x, wr.y+n)
		wr.x = 0
	case 'F':
		wr.moveTo(wr.x, wr.y-n)
		wr.x = 0
	case 'G', '`':
		wr.moveTo(param(params, 0, 1)-1, wr.y)
	case 'd':
		wr.moveTo(wr.x, param(params, 0, 1)-1)
	case 'J':
		wr.eraseDisplay(mode)
	case 'K':
		wr.eraseLine(mode)
	case 'L':
		wr.insertLines(n)
	case 'M':
		wr.deleteLines(n)
	case 'S':
		wr.scrollUp(n)
	case 'T':
		wr.scrollDown(n)
	case 'X':
		wr.eraseChars(n)
	case 'P':
		wr.deleteChars(n)
	case '@':
		wr.insertChars(n)
	case 'r':
		wr.setRegion(param(params, 0, 1)-1, param(params, 1, wr.height)-1)
	case 's':
		wr.saveCursor()
	case 'u':
		wr.restoreCursor()
	case 'I':
		for i := 0; i < n; i++ {
			wr.tab()
		}
	case 'Z':
		for i := 0; i < n; i++ {
			wr.backTab()
		}
	}
	// h, l (ANSI modes), n (reports), c (attributes), t (window), q (cursor
	// style), g (tab stops), b (repeat): nothing a console can answer or do.
}

// param returns params[i], with 0 or a missing value meaning def.
func param(params []int, i, def int) int {
	if i < len(params) && params[i] != 0 {
		return params[i]
	}
	return def
}

func parseParams(b []byte) []int {
	if len(b) == 0 {
		return nil
	}
	out := make([]int, 0, 8)
	cur := 0
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			cur = cur*10 + int(c-'0')
			if cur > 1<<20 {
				cur = 1 << 20
			}
		case c == ';' || c == ':':
			out = append(out, cur)
			cur = 0
		}
	}
	return append(out, cur)
}

func (wr *Writer) privateModes(params []int, set bool) {
	for _, p := range params {
		switch p {
		case 25:
			wr.setCursorVisible(set)
		case 7:
			wr.wrap = set
		case 47, 1047, 1049:
			// Alternate screen: the owner restores the saved buffer on
			// exit; here the switch is a clear screen and a home cursor.
			if set {
				wr.eraseDisplay(2)
				wr.moveTo(0, 0)
			}
		}
		// mouse, focus, bracketed paste, synchronized output, origin mode,
		// column mode, blinking: ignored.
	}
}

func (wr *Writer) sgr(params []int) {
	if len(params) == 0 {
		params = []int{0}
	}
	for i := 0; i < len(params); i++ {
		p := params[i]
		switch {
		case p == 0:
			wr.cur = cursorState{fg: defaultFG}
		case p == 1:
			wr.cur.bold = true
		case p == 2:
			wr.cur.dim = true
		case p == 4:
			wr.cur.underline = true
		case p == 7:
			wr.cur.reverse = true
		case p == 21 || p == 24:
			wr.cur.underline = false
		case p == 22:
			wr.cur.bold, wr.cur.dim = false, false
		case p == 27:
			wr.cur.reverse = false
		case p >= 30 && p <= 37:
			wr.cur.fg = xterm4(p - 30)
		case p == 39:
			wr.cur.fg = defaultFG
		case p >= 40 && p <= 47:
			wr.cur.bg = xterm4(p - 40)
		case p == 49:
			wr.cur.bg = defaultBG
		case p >= 90 && p <= 97:
			wr.cur.fg = xterm4(p-90) | fgIntensity
		case p >= 100 && p <= 107:
			wr.cur.bg = xterm4(p-100) | fgIntensity
		case (p == 38 || p == 48) && i+1 < len(params):
			color, used := extendedColor(params[i+1:])
			if used == 0 {
				return
			}
			i += used
			if p == 38 {
				wr.cur.fg = color
			} else {
				wr.cur.bg = color
			}
		}
	}
	wr.attrSet = false
}

// extendedColor parses ";5;n" or ";2;r;g;b" after a 38/48 and returns the
// console colour and the number of parameters consumed.
func extendedColor(params []int) (color uint16, used int) {
	if params[0] == 5 && len(params) >= 2 {
		n := params[1]
		if n < 16 {
			// The first sixteen xterm colours are the console colours by index.
			return xterm4(n&7) | uint16(n>>3)*fgIntensity, 2
		}
		return nearest16(palette256(n)), 2
	}
	if params[0] == 2 && len(params) >= 4 {
		return nearest16([3]int{params[1], params[2], params[3]}), 4
	}
	return 0, 0
}

// cursor motion -----------------------------------------------------------

func (wr *Writer) moveTo(x, y int) {
	wr.x = clamp(x, 0, wr.width-1)
	wr.y = clamp(y, 0, wr.height-1)
}

func (wr *Writer) lineFeed() {
	if wr.y == wr.bottom {
		wr.scrollUp(1)
	} else if wr.y < wr.height-1 {
		wr.y++
	}
	wr.pending = false
}

func (wr *Writer) reverseIndex() {
	if wr.y == wr.top {
		wr.scrollDown(1)
	} else if wr.y > 0 {
		wr.y--
	}
	wr.pending = false
}

func (wr *Writer) tab() {
	wr.x = min((wr.x/8+1)*8, wr.width-1)
	wr.pending = false
}

func (wr *Writer) backTab() {
	wr.x = max(0, (wr.x/8)*8-8)
	wr.pending = false
}

func (wr *Writer) saveCursor() {
	wr.cur.x, wr.cur.y = min(wr.x, wr.width-1), wr.y
	wr.saved = wr.cur
}

func (wr *Writer) restoreCursor() {
	wr.cur = wr.saved
	wr.attrSet = false
	wr.moveTo(wr.cur.x, wr.cur.y)
}

func (wr *Writer) reset() {
	wr.cur = cursorState{fg: defaultFG}
	wr.saved = wr.cur
	wr.attrSet = false
	wr.top, wr.bottom = 0, wr.height-1
	wr.wrap = true
	wr.eraseDisplay(2)
	wr.moveTo(0, 0)
}

func (wr *Writer) setRegion(top, bottom int) {
	top = clamp(top, 0, wr.height-1)
	bottom = clamp(bottom, 0, wr.height-1)
	if top >= bottom {
		wr.top, wr.bottom = 0, wr.height-1
	} else {
		wr.top, wr.bottom = top, bottom
	}
	wr.moveTo(0, 0)
}

// eraseAttr is the attribute of an erased cell: the current background
// (back colour erase), the default foreground, no flags.
func (wr *Writer) eraseAttr() uint16 {
	return wr.cur.bg<<4 | defaultFG
}

func (wr *Writer) eraseDisplay(mode int) {
	switch mode {
	case 0:
		wr.eraseLine(0)
		if wr.y+1 <= wr.height-1 {
			wr.fill(0, wr.y+1, (wr.height-1-wr.y)*wr.width, wr.eraseAttr())
		}
	case 1:
		if wr.y > 0 {
			wr.fill(0, 0, wr.y*wr.width, wr.eraseAttr())
		}
		wr.fill(0, wr.y, min(wr.x, wr.width-1)+1, wr.eraseAttr())
	default:
		wr.fill(0, 0, wr.width*wr.height, wr.eraseAttr())
	}
}

func (wr *Writer) eraseLine(mode int) {
	switch mode {
	case 0:
		wr.fill(min(wr.x, wr.width), wr.y, wr.width-min(wr.x, wr.width), wr.eraseAttr())
	case 1:
		wr.fill(0, wr.y, min(wr.x, wr.width-1)+1, wr.eraseAttr())
	default:
		wr.fill(0, wr.y, wr.width, wr.eraseAttr())
	}
}

func (wr *Writer) eraseChars(n int) {
	n = min(n, wr.width-min(wr.x, wr.width))
	wr.fill(min(wr.x, wr.width), wr.y, n, wr.eraseAttr())
}

func (wr *Writer) deleteChars(n int) {
	x := min(wr.x, wr.width-1)
	n = min(n, wr.width-x)
	if n == 0 {
		return
	}
	row := smallRect{Left: int16(x), Top: int16(wr.y), Right: int16(wr.width - 1), Bottom: int16(wr.y)}
	if n >= wr.width-x {
		wr.fill(x, wr.y, n, wr.eraseAttr())
		return
	}
	src := smallRect{Left: int16(x + n), Top: int16(wr.y), Right: int16(wr.width - 1), Bottom: int16(wr.y)}
	wr.scroll(src, row, coord{X: int16(x), Y: int16(wr.y)}, wr.blank())
}

func (wr *Writer) insertChars(n int) {
	x := min(wr.x, wr.width-1)
	n = min(n, wr.width-x)
	if n == 0 {
		return
	}
	row := smallRect{Left: int16(x), Top: int16(wr.y), Right: int16(wr.width - 1), Bottom: int16(wr.y)}
	if n >= wr.width-x {
		wr.fill(x, wr.y, n, wr.eraseAttr())
		return
	}
	src := smallRect{Left: int16(x), Top: int16(wr.y), Right: int16(wr.width - 1 - n), Bottom: int16(wr.y)}
	wr.scroll(src, row, coord{X: int16(x + n), Y: int16(wr.y)}, wr.blank())
}

func (wr *Writer) blank() consoleCharInfo {
	return consoleCharInfo{Char: ' ', Attributes: wr.eraseAttr()}
}

func (wr *Writer) regionRect() smallRect {
	return smallRect{Left: 0, Top: int16(wr.top), Right: int16(wr.width - 1), Bottom: int16(wr.bottom)}
}

func (wr *Writer) insertLines(n int) {
	if wr.y < wr.top || wr.y > wr.bottom {
		return
	}
	size := wr.bottom - wr.y + 1
	n = min(n, size)
	if n >= size {
		wr.fill(0, wr.y, size*wr.width, wr.eraseAttr())
	} else {
		src := smallRect{Left: 0, Top: int16(wr.y), Right: int16(wr.width - 1), Bottom: int16(wr.bottom - n)}
		wr.scroll(src, wr.regionRect(), coord{X: 0, Y: int16(wr.y + n)}, wr.blank())
	}
	wr.x = 0
}

func (wr *Writer) deleteLines(n int) {
	if wr.y < wr.top || wr.y > wr.bottom {
		return
	}
	size := wr.bottom - wr.y + 1
	n = min(n, size)
	if n >= size {
		wr.fill(0, wr.y, size*wr.width, wr.eraseAttr())
	} else {
		src := smallRect{Left: 0, Top: int16(wr.y + n), Right: int16(wr.width - 1), Bottom: int16(wr.bottom)}
		wr.scroll(src, wr.regionRect(), coord{X: 0, Y: int16(wr.y)}, wr.blank())
	}
	wr.x = 0
}

func (wr *Writer) scrollUp(n int) {
	size := wr.bottom - wr.top + 1
	n = min(n, size)
	if n >= size {
		wr.fill(0, wr.top, size*wr.width, wr.eraseAttr())
		return
	}
	src := smallRect{Left: 0, Top: int16(wr.top + n), Right: int16(wr.width - 1), Bottom: int16(wr.bottom)}
	wr.scroll(src, wr.regionRect(), coord{X: 0, Y: int16(wr.top)}, wr.blank())
}

func (wr *Writer) scrollDown(n int) {
	size := wr.bottom - wr.top + 1
	n = min(n, size)
	if n >= size {
		wr.fill(0, wr.top, size*wr.width, wr.eraseAttr())
		return
	}
	src := smallRect{Left: 0, Top: int16(wr.top), Right: int16(wr.width - 1), Bottom: int16(wr.bottom - n)}
	wr.scroll(src, wr.regionRect(), coord{X: 0, Y: int16(wr.top + n)}, wr.blank())
}

// text ----------------------------------------------------------------------

func (wr *Writer) writeText(b []byte) error {
	if len(wr.runeBuf) > 0 {
		b = append(wr.runeBuf, b...)
		wr.runeBuf = wr.runeBuf[:0]
	}
	for len(b) > 0 {
		if !utf8.FullRune(b) {
			// A rune split between two Write calls: kept until the rest arrives.
			wr.runeBuf = append(wr.runeBuf, b...)
			break
		}
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if err := wr.putRune(r); err != nil {
			return err
		}
	}
	return nil
}

func (wr *Writer) putRune(r rune) error {
	width := runeWidth(r)
	if width == 0 {
		return nil
	}
	if wr.pending {
		wr.pending = false
		if !wr.wrap {
			// Autowrap off: printing in the last column replaces it (xterm).
			wr.x = wr.width - 1
		} else {
			wr.x = 0
			wr.lineFeed()
		}
	}
	if wr.x+width > wr.width {
		if !wr.wrap {
			return nil
		}
		wr.x = 0
		wr.lineFeed()
	}
	attr := wr.cur.attr()
	// A write that reaches the last cell of the buffer could make the console
	// scroll on its own; that cell goes through WriteConsoleOutputW instead.
	if wr.y == wr.height-1 && wr.x+width >= wr.width {
		cells := []consoleCharInfo{{Char: uint16(r), Attributes: attr}}
		if width == 2 {
			cells[0].Attributes |= lvbLeadingByte
			cells = append(cells, consoleCharInfo{Attributes: attr | lvbTrailingByte})
		}
		if err := wr.writeCells(wr.x, wr.y, cells); err != nil {
			return err
		}
	} else {
		if !wr.attrSet || attr != wr.lastAttr || wr.gen != wr.conn.generation {
			if err := wr.setAttr(attr); err != nil {
				return err
			}
			wr.lastAttr, wr.attrSet, wr.gen = attr, true, wr.conn.generation
		}
		if err := wr.setCursor(wr.x, wr.y); err != nil {
			return err
		}
		var units [2]uint16
		n := utf16Encode(r, units[:])
		if _, err := wr.writeText16(units[:n]); err != nil {
			return err
		}
	}
	wr.x += width
	if wr.x >= wr.width {
		wr.pending = true
		wr.x = wr.width
	}
	return nil
}

func utf16Encode(r rune, dst []uint16) int {
	switch {
	case r < 0x10000:
		dst[0] = uint16(r)
		return 1
	case r <= 0x10ffff:
		r -= 0x10000
		dst[0] = uint16(0xd800 + (r >> 10))
		dst[1] = uint16(0xdc00 + (r & 0x3ff))
		return 2
	default:
		dst[0] = uint16(0xfffd)
		return 1
	}
}

// runeWidth is the number of cells a rune occupies (go-runewidth's table,
// reduced to the ranges a TUI meets).
func runeWidth(r rune) int {
	switch {
	case r == 0, r < 0x20, r >= 0x7f && r < 0xa0:
		return 0
	case r >= 0x0300 && r <= 0x036f, r >= 0x200b && r <= 0x200f, r == 0xfeff, r >= 0xfe00 && r <= 0xfe0f:
		return 0
	case r >= 0x1100 && r <= 0x115f, r == 0x2329, r == 0x232a,
		r >= 0x2e80 && r <= 0xa4cf && r != 0x303f,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f,
		r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}

// OSC -----------------------------------------------------------------------

func (wr *Writer) runOsc() {
	osc := wr.osc
	wr.osc = wr.osc[:0]
	for i := 0; i < len(osc); i++ {
		if osc[i] == ';' {
			switch string(osc[:i]) {
			case "0", "2":
				wr.setTitle(string(osc[i+1:]))
			}
			return
		}
	}
}

// colours -------------------------------------------------------------------

// cga is the legacy console palette in Win32 bit order (blue, green, red,
// intensity): index 1 is blue, 4 is red.
var cga = [16][3]int{
	{0, 0, 0},
	{0, 0, 170},
	{0, 170, 0},
	{0, 170, 170},
	{170, 0, 0},
	{170, 0, 170},
	{170, 170, 0},
	{170, 170, 170},
	{85, 85, 85},
	{85, 85, 255},
	{85, 255, 85},
	{85, 255, 255},
	{255, 85, 85},
	{255, 85, 255},
	{255, 255, 85},
	{255, 255, 255},
}

// xterm4 maps an xterm colour index (1 red, 2 green, 4 blue) to console bits
// (1 blue, 2 green, 4 red).
func xterm4(i int) uint16 {
	return uint16(i&1)<<2 | uint16(i&2) | uint16(i>>2)&1
}

// palette256 is the xterm 256-colour palette as RGB.
func palette256(n int) [3]int {
	switch {
	case n < 232:
		c := n - 16
		level := func(i int) int {
			if i == 0 {
				return 0
			}
			return 55 + 40*(i-1)
		}
		return [3]int{level(c / 36), level(c % 36 / 6), level(c % 6)}
	default:
		g := 8 + 10*(n-232)
		return [3]int{g, g, g}
	}
}

// nearest16 returns the console colour closest to rgb.
func nearest16(rgb [3]int) uint16 {
	best, bestDist := 0, 1<<30
	for i, c := range cga {
		d := (c[0]-rgb[0])*(c[0]-rgb[0]) + (c[1]-rgb[1])*(c[1]-rgb[1]) + (c[2]-rgb[2])*(c[2]-rgb[2])
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return uint16(best)
}

// helpers -------------------------------------------------------------------

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Console operations. Each one goes through the conn, which reopens the
// handle when the console reports a broken connection.

func (wr *Writer) info() (info consoleScreenBufferInfo, err error) {
	err = wr.conn.do(func(h Handle) error {
		var e error
		info, e = h.info()
		return e
	})
	return info, err
}

func (wr *Writer) setCursor(x, y int) error {
	return wr.conn.do(func(h Handle) error { return h.setCursor(x, y) })
}

func (wr *Writer) setAttr(attr uint16) error {
	return wr.conn.do(func(h Handle) error { return h.setAttribute(attr) })
}

func (wr *Writer) fill(x, y, n int, attr uint16) error {
	return wr.conn.do(func(h Handle) error { return h.fillCells(x, y, n, attr) })
}

func (wr *Writer) scroll(src, clip smallRect, dest coord, fill consoleCharInfo) error {
	return wr.conn.do(func(h Handle) error { return h.scroll(src, clip, dest, fill) })
}

func (wr *Writer) writeText16(units []uint16) (n int, err error) {
	err = wr.conn.do(func(h Handle) error {
		var e error
		n, e = h.writeText(units)
		return e
	})
	return n, err
}

func (wr *Writer) writeCells(x, y int, cells []consoleCharInfo) error {
	return wr.conn.do(func(h Handle) error { return h.writeCells(x, y, cells) })
}

func (wr *Writer) setCursorVisible(visible bool) error {
	return wr.conn.do(func(h Handle) error { return h.setCursorVisible(visible) })
}

func (wr *Writer) setTitle(title string) error {
	return wr.conn.do(func(h Handle) error { return h.setTitle(title) })
}
