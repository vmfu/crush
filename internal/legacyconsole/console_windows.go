//go:build windows

package legacyconsole

import (
	"fmt"
	"syscall"
	"unsafe"
)

// Handle is a Win32 console handle.
type Handle uintptr

const (
	genericRead           = 0x80000000
	genericWrite          = 0x40000000
	fileShareRead         = 1
	fileShareWrite        = 2
	openExisting          = 3
	consoleTextmodeBuffer = 1

	// Text attribute bits (Win32 order: blue, green, red, intensity).
	fgBlue      = 0x0001
	fgGreen     = 0x0002
	fgRed       = 0x0004
	fgIntensity = 0x0008
	bgIntensity = 0x0080

	// Leading/trailing byte flags of a cell; underline is one of them.
	lvbUnderline      = 0x8000
	lvbReverse        = 0x4000
	lvbLeadingByte    = 0x0100
	lvbTrailingByte   = 0x0200
	enableLVBGridWide = 0x0010

	// Console mode flags.
	enableProcessedInput            = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableWindowInput               = 0x0008
	enableMouseInput                = 0x0010
	enableQuickEditMode             = 0x0040
	enableExtendedFlags             = 0x0080
	enableVirtualTerminalInput      = 0x0200
	enableVirtualTerminalProcessing = 0x0004
)

type coord struct{ X, Y int16 }

type smallRect struct{ Left, Top, Right, Bottom int16 }

type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

type consoleCursorInfo struct {
	Size    uint32
	Visible int32
}

type consoleCharInfo struct {
	Char       uint16
	Attributes uint16
}

// keyEventRecord mirrors KEY_EVENT_RECORD; the union is kept as raw bytes so
// that MOUSE_EVENT_RECORD and WINDOW_BUFFER_SIZE_RECORD can be decoded from
// the same INPUT_RECORD array.
type inputRecord struct {
	EventType uint16
	_         uint16
	Event     [16]byte
}

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procCreateConsoleScreenBuffer     = modKernel32.NewProc("CreateConsoleScreenBuffer")
	procGetConsoleScreenBufferInfo    = modKernel32.NewProc("GetConsoleScreenBufferInfo")
	procSetConsoleScreenBufferSize    = modKernel32.NewProc("SetConsoleScreenBufferSize")
	procSetConsoleCursorPosition      = modKernel32.NewProc("SetConsoleCursorPosition")
	procGetConsoleCursorInfo          = modKernel32.NewProc("GetConsoleCursorInfo")
	procSetConsoleCursorInfo          = modKernel32.NewProc("SetConsoleCursorInfo")
	procSetConsoleTextAttribute       = modKernel32.NewProc("SetConsoleTextAttribute")
	procWriteConsoleW                 = modKernel32.NewProc("WriteConsoleW")
	procWriteConsoleOutputW           = modKernel32.NewProc("WriteConsoleOutputW")
	procFillConsoleOutputCharacterW   = modKernel32.NewProc("FillConsoleOutputCharacterW")
	procFillConsoleOutputAttribute    = modKernel32.NewProc("FillConsoleOutputAttribute")
	procScrollConsoleScreenBufferW    = modKernel32.NewProc("ScrollConsoleScreenBufferW")
	procReadConsoleOutputW            = modKernel32.NewProc("ReadConsoleOutputW")
	procReadConsoleOutputCharacterW   = modKernel32.NewProc("ReadConsoleOutputCharacterW")
	procReadConsoleOutputAttribute    = modKernel32.NewProc("ReadConsoleOutputAttribute")
	procSetConsoleTitleW              = modKernel32.NewProc("SetConsoleTitleW")
	procGetConsoleTitleW              = modKernel32.NewProc("GetConsoleTitleW")
	procGetConsoleMode                = modKernel32.NewProc("GetConsoleMode")
	procSetConsoleMode                = modKernel32.NewProc("SetConsoleMode")
	procReadConsoleInputW             = modKernel32.NewProc("ReadConsoleInputW")
	procWriteConsoleInputW            = modKernel32.NewProc("WriteConsoleInputW")
	procGetNumberOfConsoleInputEvents = modKernel32.NewProc("GetNumberOfConsoleInputEvents")
	procWaitForSingleObject           = modKernel32.NewProc("WaitForSingleObject")
	procSetConsoleWindowInfo          = modKernel32.NewProc("SetConsoleWindowInfo")
	procGetConsoleWindow              = modKernel32.NewProc("GetConsoleWindow")
	procFreeConsole                   = modKernel32.NewProc("FreeConsole")
	procAttachConsole                 = modKernel32.NewProc("AttachConsole")
	procAllocConsole                  = modKernel32.NewProc("AllocConsole")
	procCloseHandle                   = modKernel32.NewProc("CloseHandle")
	procSetActiveScreenBuffer         = modKernel32.NewProc("SetConsoleActiveScreenBuffer")
)

var (
	modUser32      = syscall.NewLazyDLL("user32.dll")
	procShowWindow = modUser32.NewProc("ShowWindow")
)

func boolCall(proc *syscall.LazyProc, args ...uintptr) error {
	r, _, err := proc.Call(args...)
	if r == 0 {
		return err
	}
	return nil
}

// OpenInput opens CONIN$, OpenOutput opens CONOUT$: the console's input and
// active screen buffer, whatever the standard handles are.
func OpenInput() (Handle, error)  { return openConsole("CONIN$") }
func OpenOutput() (Handle, error) { return openConsole("CONOUT$") }

func openConsole(name string) (Handle, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, err := syscall.CreateFile(p, genericRead|genericWrite, fileShareRead|fileShareWrite, nil, openExisting, 0, 0)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", name, err)
	}
	return Handle(h), nil
}

// NewScreenBuffer creates a private (not displayed) text buffer.
func NewScreenBuffer() (Handle, error) {
	r, _, err := procCreateConsoleScreenBuffer.Call(genericRead|genericWrite, fileShareRead|fileShareWrite, 0, consoleTextmodeBuffer, 0)
	if r == 0 {
		return 0, fmt.Errorf("CreateConsoleScreenBuffer: %w", err)
	}
	return Handle(r), nil
}

func (h Handle) Close() error { return boolCall(procCloseHandle, uintptr(h)) }

// activate makes the buffer the active one shown in the console window.
func (h Handle) activate() error { return boolCall(procSetActiveScreenBuffer, uintptr(h)) }

func (h Handle) info() (consoleScreenBufferInfo, error) {
	var info consoleScreenBufferInfo
	if err := boolCall(procGetConsoleScreenBufferInfo, uintptr(h), uintptr(unsafe.Pointer(&info))); err != nil {
		return info, fmt.Errorf("GetConsoleScreenBufferInfo: %w", err)
	}
	return info, nil
}

func (h Handle) setSize(width, height int) error {
	return boolCall(procSetConsoleScreenBufferSize, uintptr(h), uintptr(uint32(uint16(width))|uint32(uint16(height))<<16))
}

func (h Handle) setWindow(left, top, right, bottom int) error {
	r := smallRect{int16(left), int16(top), int16(right), int16(bottom)}
	return boolCall(procSetConsoleWindowInfo, uintptr(h), 1, uintptr(unsafe.Pointer(&r)))
}

func (h Handle) setCursor(x, y int) error {
	return boolCall(procSetConsoleCursorPosition, uintptr(h), uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
}

func (h Handle) getMode() (uint32, error) {
	var mode uint32
	if err := boolCall(procGetConsoleMode, uintptr(h), uintptr(unsafe.Pointer(&mode))); err != nil {
		return 0, fmt.Errorf("GetConsoleMode: %w", err)
	}
	return mode, nil
}

func (h Handle) setMode(mode uint32) error {
	return boolCall(procSetConsoleMode, uintptr(h), uintptr(mode))
}

func (h Handle) setCursorVisible(visible bool) error {
	var info consoleCursorInfo
	if err := boolCall(procGetConsoleCursorInfo, uintptr(h), uintptr(unsafe.Pointer(&info))); err != nil {
		return fmt.Errorf("GetConsoleCursorInfo: %w", err)
	}
	v := int32(0)
	if visible {
		v = 1
	}
	if info.Visible == v {
		return nil
	}
	info.Visible = v
	return boolCall(procSetConsoleCursorInfo, uintptr(h), uintptr(unsafe.Pointer(&info)))
}

func (h Handle) setTitle(title string) error {
	p, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	return boolCall(procSetConsoleTitleW, uintptr(unsafe.Pointer(p)))
}

func (h Handle) setAttribute(attr uint16) error {
	return boolCall(procSetConsoleTextAttribute, uintptr(h), uintptr(attr))
}

// writeText writes UTF-16 text at the console's own cursor and lets the
// console advance it.
func (h Handle) writeText(text []uint16) (int, error) {
	if len(text) == 0 {
		return 0, nil
	}
	var written uint32
	if err := boolCall(procWriteConsoleW, uintptr(h), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), uintptr(unsafe.Pointer(&written)), 0); err != nil {
		return 0, fmt.Errorf("WriteConsoleW: %w", err)
	}
	return int(written), nil
}

// writeCells writes cells at absolute coordinates without moving the cursor
// and without scrolling, clipping at the edge of the buffer.
func (h Handle) writeCells(x, y int, cells []consoleCharInfo) error {
	if len(cells) == 0 {
		return nil
	}
	size := coord{X: int16(len(cells)), Y: 1}
	rect := smallRect{Left: int16(x), Top: int16(y), Right: int16(x + len(cells) - 1), Bottom: int16(y)}
	if err := boolCall(procWriteConsoleOutputW, uintptr(h), uintptr(unsafe.Pointer(&cells[0])),
		uintptr(uint32(uint16(size.X))|uint32(uint16(size.Y))<<16), 0, uintptr(unsafe.Pointer(&rect))); err != nil {
		return fmt.Errorf("WriteConsoleOutputW: %w", err)
	}
	return nil
}

// fillCells fills n cells with blanks of the given attribute, linearly from
// (x, y) on, the way the console's own fill functions do.
func (h Handle) fillCells(x, y, n int, attr uint16) error {
	if n <= 0 {
		return nil
	}
	start := uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16)
	var done uint32
	if err := boolCall(procFillConsoleOutputCharacterW, uintptr(h), uintptr(' '), uintptr(n), start, uintptr(unsafe.Pointer(&done))); err != nil {
		return fmt.Errorf("FillConsoleOutputCharacterW: %w", err)
	}
	if err := boolCall(procFillConsoleOutputAttribute, uintptr(h), uintptr(attr), uintptr(n), start, uintptr(unsafe.Pointer(&done))); err != nil {
		return fmt.Errorf("FillConsoleOutputAttribute: %w", err)
	}
	return nil
}

// scroll moves the rectangle src to dest; the part of clip left uncovered is
// filled with fill.
func (h Handle) scroll(src smallRect, clip smallRect, dest coord, fill consoleCharInfo) error {
	if err := boolCall(procScrollConsoleScreenBufferW, uintptr(h), uintptr(unsafe.Pointer(&src)), uintptr(unsafe.Pointer(&clip)),
		uintptr(uint32(uint16(dest.X))|uint32(uint16(dest.Y))<<16), uintptr(unsafe.Pointer(&fill))); err != nil {
		return fmt.Errorf("ScrollConsoleScreenBufferW: %w", err)
	}
	return nil
}

// readCells returns the text of each row and the attribute of each cell of
// the whole buffer.
func (h Handle) readCells() (rows []string, attrs [][]uint16, err error) {
	info, err := h.info()
	if err != nil {
		return nil, nil, err
	}
	w, hgt := int(info.Size.X), int(info.Size.Y)
	chars := make([]uint16, w*hgt)
	var read uint32
	if err := boolCall(procReadConsoleOutputCharacterW, uintptr(h), uintptr(unsafe.Pointer(&chars[0])), uintptr(len(chars)), 0, uintptr(unsafe.Pointer(&read))); err != nil {
		return nil, nil, fmt.Errorf("ReadConsoleOutputCharacterW: %w", err)
	}
	attrs = make([][]uint16, hgt)
	a := make([]uint16, w*hgt)
	if err := boolCall(procReadConsoleOutputAttribute, uintptr(h), uintptr(unsafe.Pointer(&a[0])), uintptr(len(a)), 0, uintptr(unsafe.Pointer(&read))); err != nil {
		return nil, nil, fmt.Errorf("ReadConsoleOutputAttribute: %w", err)
	}
	for y := 0; y < hgt; y++ {
		attrs[y] = a[y*w : (y+1)*w]
		rows = append(rows, string(utf16Decode(chars[y*w:(y+1)*w])))
	}
	return rows, attrs, nil
}

// readAllCells returns every cell of the buffer, row by row.
func (h Handle) readAllCells() (cells []consoleCharInfo, width, height int, err error) {
	info, err := h.info()
	if err != nil {
		return nil, 0, 0, err
	}
	width, height = int(info.Size.X), int(info.Size.Y)
	cells = make([]consoleCharInfo, width*height)
	for y := 0; y < height; y += chunkRows {
		n := min(chunkRows, height-y)
		if err := h.readCellsRect(cells[y*width:(y+n)*width], width, n, 0, y); err != nil {
			return nil, 0, 0, err
		}
	}
	return cells, width, height, nil
}

// writeAllCells writes every cell back, in chunks the console accepts.
func (h Handle) writeAllCells(cells []consoleCharInfo, width, height int) error {
	for y := 0; y < height; y += chunkRows {
		n := min(chunkRows, height-y)
		if err := h.writeCellsRect(cells[y*width:(y+n)*width], width, n, 0, y); err != nil {
			return err
		}
	}
	return nil
}

const chunkRows = 256

func (h Handle) readCellsRect(dst []consoleCharInfo, width, rows, x, y int) error {
	size := coord{X: int16(width), Y: int16(rows)}
	rect := smallRect{Left: int16(x), Top: int16(y), Right: int16(x + width - 1), Bottom: int16(y + rows - 1)}
	if err := boolCall(procReadConsoleOutputW, uintptr(h), uintptr(unsafe.Pointer(&dst[0])),
		uintptr(uint32(uint16(size.X))|uint32(uint16(size.Y))<<16), 0, uintptr(unsafe.Pointer(&rect))); err != nil {
		return fmt.Errorf("ReadConsoleOutputW: %w", err)
	}
	return nil
}

func (h Handle) writeCellsRect(src []consoleCharInfo, width, rows, x, y int) error {
	size := coord{X: int16(width), Y: int16(rows)}
	rect := smallRect{Left: int16(x), Top: int16(y), Right: int16(x + width - 1), Bottom: int16(y + rows - 1)}
	if err := boolCall(procWriteConsoleOutputW, uintptr(h), uintptr(unsafe.Pointer(&src[0])),
		uintptr(uint32(uint16(size.X))|uint32(uint16(size.Y))<<16), 0, uintptr(unsafe.Pointer(&rect))); err != nil {
		return fmt.Errorf("WriteConsoleOutputW: %w", err)
	}
	return nil
}

func (h Handle) getTitle() (string, error) {
	buf := make([]uint16, 64*1024)
	r, _, err := procGetConsoleTitleW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 && err != syscall.Errno(0) {
		return "", fmt.Errorf("GetConsoleTitleW: %w", err)
	}
	return string(utf16Decode(buf[:r])), nil
}

// StdoutIsConsole reports whether the process's standard output is the
// console (not a file or a pipe).
func StdoutIsConsole() bool {
	stdout, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE)
	if err != nil {
		return false
	}
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(uintptr(stdout), uintptr(unsafe.Pointer(&mode)))
	return r != 0
}

// Text returns the text rows of the screen buffer h.
func (h Handle) Text() ([]string, error) {
	rows, _, err := h.readCells()
	return rows, err
}

// AllocateHiddenConsole gives the calling process a console of its own
// without a window: any console it had is released first. Tests and
// headless runs use it to drive console programs the way a user would.
func AllocateHiddenConsole() error {
	procFreeConsole.Call()
	if r, _, err := procAllocConsole.Call(); r == 0 {
		return fmt.Errorf("AllocConsole: %w", err)
	}
	if w, _, _ := procGetConsoleWindow.Call(); w != 0 {
		procShowWindow.Call(w, 0) // SW_HIDE
	}
	return nil
}

// ResizeConsole sets the console window and its active buffer to width by
// height at the origin: a terminal of that size.
func ResizeConsole(width, height int) error {
	out, err := OpenOutput()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := out.setWindow(0, 0, width-1, height-1); err != nil {
		return fmt.Errorf("console window %dx%d: %w", width, height, err)
	}
	if err := out.setSize(width, height); err != nil {
		return fmt.Errorf("console buffer %dx%d: %w", width, height, err)
	}
	return nil
}

// ReadScreen returns the text rows of the console's active buffer.
func ReadScreen() ([]string, error) {
	out, err := OpenOutput()
	if err != nil {
		return nil, err
	}
	defer out.Close()
	rows, _, err := out.readCells()
	return rows, err
}

// AttachTo attaches the process to the console of process pid (the caller
// must not have a console: Detach first).
func AttachTo(pid uint32) error {
	return boolCall(procAttachConsole, uintptr(pid))
}

// Detach releases the process's console.
func Detach() error {
	return boolCall(procFreeConsole)
}

// SendKey writes one key press (down and up) into the console's input
// buffer: vk is the virtual key code, ch the character (a control byte for
// Ctrl combinations), state the control key state.
func SendKey(vk uint16, ch rune, state uint32) error {
	in, err := OpenInput()
	if err != nil {
		return err
	}
	defer in.Close()
	return in.writeRecords([]inputRecord{keyRecord(true, vk, ch, state, 1), keyRecord(false, vk, ch, state, 1)})
}

// writeRecords puts records into the console input buffer: tests inject keys
// with it and Close wakes a blocking read.
func (h Handle) writeRecords(records []inputRecord) error {
	if len(records) == 0 {
		return nil
	}
	var written uint32
	if err := boolCall(procWriteConsoleInputW, uintptr(h), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&written))); err != nil {
		return fmt.Errorf("WriteConsoleInputW: %w", err)
	}
	return nil
}

// keyRecord builds a key event record; repeat is the number of keystrokes it
// stands for.
func keyRecord(keyDown bool, vk uint16, ch rune, state uint32, repeat uint16) inputRecord {
	var rec inputRecord
	rec.EventType = keyEvent
	k := (*keyEventRecord)(unsafe.Pointer(&rec.Event[0]))
	k.KeyDown = int32(0)
	if keyDown {
		k.KeyDown = 1
	}
	k.RepeatCount = max(repeat, 1)
	k.VirtualKeyCode = vk
	k.UnicodeChar = uint16(ch)
	k.ControlKeyState = state
	return rec
}

// sizeRecord is a screen buffer size event.
func sizeRecord() inputRecord {
	var rec inputRecord
	rec.EventType = windowBufferSizeEvent
	return rec
}

func utf16Decode(s []uint16) []rune {
	out := make([]rune, 0, len(s))
	for i := 0; i < len(s); i++ {
		r := rune(s[i])
		if r >= 0xd800 && r <= 0xdbff && i+1 < len(s) {
			if lo := rune(s[i+1]); lo >= 0xdc00 && lo <= 0xdfff {
				r = (r-0xd800)<<10 | (lo - 0xdc00) + 0x10000
				i++
			}
		}
		out = append(out, r)
	}
	return out
}
