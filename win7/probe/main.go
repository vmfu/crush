// Command win7probe reports the facts a Windows 7 machine must have for the
// kit's binaries to run: the real OS version, console capabilities, the
// presence of the APIs the Go runtime and Crush depend on, and a self-test of
// the runtime paths that differ between Windows versions.
//
// The report is plain ASCII (one deliberately Unicode sample line for the
// console font) so it can be redirected to a file and carried back:
//
//	win7probe.exe > probe.txt
package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var version = "dev"

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modNtdll    = syscall.NewLazyDLL("ntdll.dll")

	procRtlGetNtVersionNumbers     = modNtdll.NewProc("RtlGetNtVersionNumbers")
	procCreateConsoleScreenBuffer  = modKernel32.NewProc("CreateConsoleScreenBuffer")
	procGetConsoleScreenBufferInfo = modKernel32.NewProc("GetConsoleScreenBufferInfo")
	procGetConsoleMode             = modKernel32.NewProc("GetConsoleMode")
	procSetConsoleMode             = modKernel32.NewProc("SetConsoleMode")
	procGetCurrentConsoleFontEx    = modKernel32.NewProc("GetCurrentConsoleFontEx")
	procGetConsoleWindow           = modKernel32.NewProc("GetConsoleWindow")
	procCloseHandle                = modKernel32.NewProc("CloseHandle")
	procWriteConsoleW              = modKernel32.NewProc("WriteConsoleW")
)

const (
	consoleTextmodeBuffer = 1
	genericRead           = 0x80000000
	genericWrite          = 0x40000000
	fileShareRead         = 1
	fileShareWrite        = 2
	openExisting          = 3

	enableProcessedInput            = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableWindowInput               = 0x0008
	enableMouseInput                = 0x0010
	enableQuickEditMode             = 0x0040
	enableExtendedFlags             = 0x0080
	enableVirtualTerminalInput      = 0x0200
	enableProcessedOutput           = 0x0001
	enableWrapAtEolOutput           = 0x0002
	enableVirtualTerminalProcessing = 0x0004
	disableNewlineAutoReturn        = 0x0008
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

type consoleFontInfoEx struct {
	Size       uint32
	Index      uint32
	FontSize   coord
	FontFamily uint32
	FontWeight uint32
	FaceName   [32]uint16
}

type modeBit struct {
	mask  uint32
	name  string
	input bool
}

var modeBits = []modeBit{
	{enableProcessedInput, "PROCESSED_INPUT", true},
	{enableLineInput, "LINE_INPUT", true},
	{enableEchoInput, "ECHO_INPUT", true},
	{enableWindowInput, "WINDOW_INPUT", true},
	{enableMouseInput, "MOUSE_INPUT", true},
	{enableQuickEditMode, "QUICK_EDIT", true},
	{enableExtendedFlags, "EXTENDED_FLAGS", true},
	{enableVirtualTerminalInput, "VT_INPUT", true},
	{enableProcessedOutput, "PROCESSED_OUTPUT", false},
	{enableWrapAtEolOutput, "WRAP_AT_EOL", false},
	{enableVirtualTerminalProcessing, "VT_PROCESSING", false},
	{disableNewlineAutoReturn, "NO_AUTO_RETURN", false},
}

type api struct {
	dll, fn, intro, use string
}

// apis lists what the Go 1.27 runtime, the standard library and the kit use.
// "use" says whether a missing function breaks something; the rest is
// informational and helps to recognise the machine's API surface.
var apis = []api{
	{"bcryptprimitives.dll", "ProcessPrng", "Windows 8", "runtime random source; the kit overlay falls back to SystemFunction036"},
	{"advapi32.dll", "SystemFunction036", "Windows 2000", "RtlGenRandom, the fallback; required on Windows 7"},
	{"advapi32.dll", "EventRegister", "Vista", "runtime ETW tracing"},
	{"advapi32.dll", "EventWriteString", "Vista", "runtime ETW tracing"},
	{"advapi32.dll", "EventSetInformation", "Windows 8", "runtime ETW tracing"},
	{"ntdll.dll", "NtCreateWaitCompletionPacket", "Windows 8", "runtime, optional (checked for nil)"},
	{"ntdll.dll", "RtlAddFunctionTable", "XP x64", "runtime stack unwinding; required"},
	{"kernel32.dll", "GetSystemTimePreciseAsFileTime", "Windows 8", "runtime, optional time source"},
	{"kernel32.dll", "GetTempPath2W", "Windows 11", "os.TempDir, optional (falls back to GetTempPathW)"},
	{"kernel32.dll", "GetQueuedCompletionStatusEx", "Vista", "network and file async I/O; required"},
	{"kernel32.dll", "CancelIoEx", "Vista", "cancelling async I/O; required"},
	{"kernel32.dll", "GetFileInformationByHandleEx", "Vista", "directory listing; required"},
	{"kernel32.dll", "SetFileInformationByHandle", "Vista", "file metadata; required"},
	{"kernel32.dll", "GetFinalPathNameByHandleW", "Vista", "file paths; required"},
	{"kernel32.dll", "CompareStringOrdinal", "Vista", "sorting and case folding; required"},
	{"kernel32.dll", "InitializeSRWLock", "Vista", "synchronization; required"},
	{"kernel32.dll", "GetTickCount64", "Vista", "timers; required"},
	{"kernel32.dll", "FlsAlloc", "Vista", "runtime thread storage; required"},
	{"kernel32.dll", "GetLogicalProcessorInformationEx", "Windows 7", "CPU topology"},
	{"kernel32.dll", "WaitOnAddress", "Windows 8", "informational"},
	{"kernel32.dll", "SetThreadDescription", "Windows 10 1607", "informational"},
	{"kernel32.dll", "CreatePseudoConsole", "Windows 10 1809", "ConPTY, informational"},
	{"api-ms-win-core-path-l1-1-0.dll", "PathCchCanonicalizeEx", "Windows 8", "x/sys/windows path helpers, lazy"},
}

var failures int

func ok(what, detail string)      { fmt.Printf("[ ok ] %s: %s\n", what, detail) }
func fail(what string, err error) { failures++; fmt.Printf("[FAIL] %s: %v\n", what, err) }
func info(what, detail string)    { fmt.Printf("[info] %s: %s\n", what, detail) }

func check(what string, err error, detail string) {
	if err != nil {
		fail(what, err)
		return
	}
	ok(what, detail)
}

func flagReport(what string, accepted bool, err error) {
	if accepted {
		ok(what, "accepted by the console")
		return
	}
	info(what, "rejected by the console ("+err.Error()+")")
}

func describeModes(mode uint32, input bool) string {
	var names []string
	for _, b := range modeBits {
		if b.input == input && mode&b.mask == b.mask {
			names = append(names, b.name)
		}
	}
	return fmt.Sprintf("0x%04x [%s]", mode, strings.Join(names, " "))
}

func osSection() {
	var major, minor, build uint32
	procRtlGetNtVersionNumbers.Call(
		uintptr(unsafe.Pointer(&major)),
		uintptr(unsafe.Pointer(&minor)),
		uintptr(unsafe.Pointer(&build)),
	)
	fmt.Printf("ntdll version fields: major=%#x minor=%#x build=%#x\n", major, minor, build)
	fmt.Printf("Windows NT %d.%d, build %d\n", major&0xff, minor&0xff, build&0xffff)
	pointerSize := 32 << (^uintptr(0) >> 63)
	fmt.Printf("process: %s/%s, pointer size %d, Go %s, probe %s\n", runtime.GOOS, runtime.GOARCH, pointerSize, runtime.Version(), version)
	arch := os.Getenv("PROCESSOR_ARCHITECTURE")
	if os.Getenv("PROCESSOR_ARCHITEW6432") != "" {
		arch += " (64-bit OS)"
	}
	info("PROCESSOR_ARCHITECTURE", arch)
}

func consoleSection() {
	stdout := os.Stdout.Fd()
	var mode uint32
	if r, _, _ := procGetConsoleMode.Call(stdout, uintptr(unsafe.Pointer(&mode))); r != 0 {
		info("stdout", "console handle, mode "+describeModes(mode, false))
	} else {
		info("stdout", "redirected (not a console handle)")
	}

	// The report is usually redirected to a file, so the console is probed
	// through CONOUT$ and CONIN$ whatever stdout is.
	name, _ := syscall.UTF16PtrFromString("CONOUT$")
	out, err := syscall.CreateFile(name, genericRead|genericWrite, fileShareRead|fileShareWrite, nil, openExisting, 0, 0)
	if err != nil {
		info("console", "none: CONOUT$ cannot be opened ("+err.Error()+")")
		return
	}
	defer syscall.CloseHandle(out)
	if r, _, _ := procGetConsoleMode.Call(uintptr(out), uintptr(unsafe.Pointer(&mode))); r != 0 {
		info("console output mode", describeModes(mode, false))
	}

	// VT output on a private screen buffer, so the visible screen is untouched.
	h, _, err := procCreateConsoleScreenBuffer.Call(
		genericRead|genericWrite, fileShareRead|fileShareWrite, 0, openExisting, consoleTextmodeBuffer)
	if h == 0 {
		fail("CreateConsoleScreenBuffer", err)
	} else {
		var m uint32
		procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&m)))
		r, _, e := procSetConsoleMode.Call(h, uintptr(m|enableVirtualTerminalProcessing))
		flagReport("ENABLE_VIRTUAL_TERMINAL_PROCESSING", r != 0, e)
		procSetConsoleMode.Call(h, uintptr(m))
		r, _, e = procSetConsoleMode.Call(h, uintptr(m|disableNewlineAutoReturn))
		flagReport("DISABLE_NEWLINE_AUTO_RETURN", r != 0, e)
		procCloseHandle.Call(h)
	}

	// VT input on CONIN$; the mode is restored.
	name, _ = syscall.UTF16PtrFromString("CONIN$")
	in, err := syscall.CreateFile(name, genericRead|genericWrite, fileShareRead|fileShareWrite, nil, openExisting, 0, 0)
	if err != nil {
		fail("open CONIN$", err)
		return
	}
	defer syscall.CloseHandle(in)
	if r, _, _ := procGetConsoleMode.Call(uintptr(in), uintptr(unsafe.Pointer(&mode))); r == 0 {
		info("console input mode", "GetConsoleMode failed")
		return
	}
	info("console input mode", describeModes(mode, true))
	r, _, e := procSetConsoleMode.Call(uintptr(in), uintptr(mode|enableVirtualTerminalInput))
	flagReport("ENABLE_VIRTUAL_TERMINAL_INPUT", r != 0, e)
	procSetConsoleMode.Call(uintptr(in), uintptr(mode))

	var csbi consoleScreenBufferInfo
	if r, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(out), uintptr(unsafe.Pointer(&csbi))); r != 0 {
		fmt.Printf("[info] screen buffer %dx%d, window %dx%d at (%d,%d), cursor (%d,%d)\n",
			csbi.Size.X, csbi.Size.Y,
			csbi.Window.Right-csbi.Window.Left+1, csbi.Window.Bottom-csbi.Window.Top+1,
			csbi.Window.Left, csbi.Window.Top,
			csbi.CursorPosition.X, csbi.CursorPosition.Y)
	}
	var font consoleFontInfoEx
	font.Size = uint32(unsafe.Sizeof(font))
	if r, _, _ := procGetCurrentConsoleFontEx.Call(uintptr(out), 0, uintptr(unsafe.Pointer(&font))); r != 0 {
		fmt.Printf("[info] console font: %q, cell %dx%d\n", utf16ToString(font.FaceName[:]), font.FontSize.X, font.FontSize.Y)
	}
	if w, _, _ := procGetConsoleWindow.Call(); w != 0 {
		info("console window", "present")
	} else {
		info("console window", "none (headless)")
	}

	// Written through WriteConsoleW, the way the kit's TUI writer works: the
	// line shows whether the console font draws Cyrillic and box drawing.
	sample := []uint16{
		'P', 'r', 'i', 'v', 'e', 't', ' ', 0x041f, 0x0440, 0x0438, 0x0432, 0x0435, 0x0442,
		' ', 0x2502, ' ', 0x250c, 0x2500, 0x2510, ' ', 0x251c, 0x2500, 0x2524, ' ', 0x2514, 0x2500, 0x2518,
		' ', 0x25cf, ' ', 0x2713, ' ', 0x2192,
	}
	var written uint32
	if r, _, _ := procWriteConsoleW.Call(uintptr(out), uintptr(unsafe.Pointer(&sample[0])), uintptr(len(sample)), uintptr(unsafe.Pointer(&written)), 0); r == 0 {
		info("font sample", "WriteConsoleW failed")
	} else {
		fmt.Println("font sample: the line written to the console shows Cyrillic, box drawing and symbols")
	}
}

func apiSection() {
	cache := map[string]*syscall.LazyDLL{}
	for _, a := range apis {
		d, found := cache[a.dll]
		if !found {
			d = syscall.NewLazyDLL(a.dll)
			cache[a.dll] = d
		}
		status := "MISSING"
		if err := d.NewProc(a.fn).Find(); err == nil {
			status = "ok"
		}
		fmt.Printf("[%-7s] %s!%s (since %s): %s\n", status, a.dll, a.fn, a.intro, a.use)
	}
}

func selfTestSection() {
	var b [32]byte
	_, err := rand.Read(b[:])
	check("crypto/rand.Read (system random source)", err, "32 bytes")

	start := time.Now()
	time.Sleep(20 * time.Millisecond)
	d := time.Since(start)
	if d < 15*time.Millisecond || d > 5*time.Second {
		fail("monotonic clock", fmt.Errorf("slept 20ms, measured %v", d))
	} else {
		ok("monotonic clock", d.String())
	}

	dir, err := os.MkdirTemp("", "win7probe")
	if err != nil {
		fail("temp dir", err)
	} else {
		defer os.RemoveAll(dir)
		a := filepath.Join(dir, "a.txt")
		err = os.WriteFile(a, []byte("hello"), 0o644)
		if err == nil {
			err = os.Rename(a, filepath.Join(dir, "b.txt"))
		}
		var data []byte
		if err == nil {
			data, err = os.ReadFile(filepath.Join(dir, "b.txt"))
		}
		if err == nil && string(data) != "hello" {
			err = fmt.Errorf("read back %q", data)
		}
		check("temp dir, write, rename, read", err, dir)
		entries, err := os.ReadDir(dir)
		check("directory listing", err, fmt.Sprintf("%d entries", len(entries)))
	}

	out, err := exec.Command("cmd.exe", "/c", "echo ok").Output()
	check("spawn cmd.exe with pipes", err, strings.TrimSpace(string(out)))

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fail("loopback TCP listen", err)
	} else {
		go func() {
			if c, err := ln.Accept(); err == nil {
				io.Copy(c, c)
				c.Close()
			}
		}()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			fail("loopback TCP dial", err)
		} else {
			buf := make([]byte, 4)
			c.SetDeadline(time.Now().Add(5 * time.Second))
			_, err = c.Write([]byte("ping"))
			if err == nil {
				_, err = io.ReadFull(c, buf)
			}
			c.Close()
			check("loopback TCP echo", err, string(buf))
		}
		ln.Close()
	}

	u, err := user.Current()
	if err != nil {
		fail("user.Current", err)
	} else {
		ok("user", u.Username+" home="+u.HomeDir)
	}
	host, err := os.Hostname()
	check("hostname", err, host)

	for _, tool := range []string{"powershell.exe", "git.exe", "rg.exe"} {
		if p, err := exec.LookPath(tool); err == nil {
			info(tool, p)
		} else {
			info(tool, "not found")
		}
	}
	if _, err := exec.LookPath("powershell.exe"); err == nil {
		out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$PSVersionTable.PSVersion.ToString()").Output()
		check("PowerShell version", err, strings.TrimSpace(string(out)))
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := 0
			for j := 0; j < 200; j++ {
				_ = make([]byte, 64<<10)
				n++
			}
			mu.Lock()
			total += n
			mu.Unlock()
		}()
	}
	wg.Wait()
	check("goroutines and allocator", nil, fmt.Sprintf("%d allocations on 8 goroutines", total))
}

func utf16ToString(s []uint16) string {
	for i, v := range s {
		if v == 0 {
			return string(utf16Decode(s[:i]))
		}
	}
	return string(utf16Decode(s))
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

func main() {
	fmt.Printf("win7probe %s (Go %s)\n\n", version, runtime.Version())
	fmt.Println("== OS ==")
	osSection()
	fmt.Println("\n== Console ==")
	consoleSection()
	fmt.Println("\n== APIs ==")
	apiSection()
	fmt.Println("\n== Self-test ==")
	selfTestSection()
	fmt.Printf("\nRESULT: %d failures\n", failures)
	if failures > 0 {
		os.Exit(1)
	}
}
