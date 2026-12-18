//go:build windows

package crushtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/legacyconsole"
)

// EnvBin names the environment variable that points the tests at the built
// Crush executable; the build sets it, go test without it skips.
const EnvBin = "CRUSHWIN7_E2E_BIN"

const leftCtrl = 0x0008

// ownConsole gives the test process a hidden console of its own of the given
// size; children inherit it, so their screen and keyboard are ours.
func ownConsole(t *testing.T, width, height int) {
	t.Helper()
	if err := legacyconsole.AllocateHiddenConsole(); err != nil {
		t.Skipf("no console available: %v", err)
	}
	if err := legacyconsole.ResizeConsole(width, height); err != nil {
		t.Fatalf("size the console: %v", err)
	}
}

// waitForScreen polls the console until done returns true or time runs out;
// it returns the last screen read.
func waitForScreen(t *testing.T, timeout time.Duration, done func(rows []string) bool) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var rows []string
	for time.Now().Before(deadline) {
		var err error
		if rows, err = legacyconsole.ReadScreen(); err == nil && done(rows) {
			return rows
		}
		time.Sleep(200 * time.Millisecond)
	}
	return rows
}

func screenHas(rows []string, text string) bool {
	for _, r := range rows {
		if strings.Contains(r, text) {
			return true
		}
	}
	return false
}

func nonBlank(rows []string) []string {
	var out []string
	for _, r := range rows {
		if strings.TrimSpace(r) != "" {
			out = append(out, strings.TrimRight(r, " "))
		}
	}
	return out
}

func dumpScreen(t *testing.T, rows []string) {
	t.Helper()
	for i, r := range nonBlank(rows) {
		t.Logf("  %2d %q", i, r)
	}
}

// looksLikeTUI: several rows drawn and a frame of box drawing or the name.
func looksLikeTUI(rows []string) bool {
	filled := nonBlank(rows)
	if len(filled) < 3 {
		return false
	}
	for _, r := range filled {
		if strings.Contains(r, "Crush") || strings.ContainsAny(r, "╭╰│─┃") {
			return true
		}
	}
	return false
}

func TestTUIStartsAndQuitsInAHiddentConsole(t *testing.T) {
	for _, exe := range crushBinaries(t) {
		t.Run(archName(exe), func(t *testing.T) { testTUIStartsAndQuits(t, exe) })
	}
}

func testTUIStartsAndQuits(t *testing.T, exe string) {
	ownConsole(t, 100, 30)
	dir := t.TempDir()
	// CRUSHWIN7_E2E_KEEP names a directory whose subdirectories are kept
	// with everything the run wrote, for looking into a failure.
	if keep := os.Getenv("CRUSHWIN7_E2E_KEEP"); keep != "" {
		dir, _ = os.MkdirTemp(keep, "e2e-*")
	}
	t.Logf("run directory: %s", dir)
	cmd, exited, _ := startCrush(t, exe, dir, "http://127.0.0.1:8080/v1", true)

	screenCh := make(chan []string, 1)
	go func() { screenCh <- waitForScreen(t, 60*time.Second, looksLikeTUI) }()
	var screen []string
	select {
	case screen = <-screenCh:
	case err := <-exited:
		screen = mustScreen(t)
		dumpScreen(t, screen)
		t.Fatalf("crush exited before drawing the TUI: %v (exit code %d)", err, cmd.ProcessState.ExitCode())
	}
	if !looksLikeTUI(screen) {
		dumpScreen(t, screen)
		t.Fatal("the TUI never drew its screen")
	}
	dumpScreen(t, screen)

	// Ctrl+C quits on an empty input; a second press covers a state where
	// the first one only cleared something.
	if err := legacyconsole.SendKey('C', 0x03, leftCtrl); err != nil {
		t.Fatal(err)
	}
	var err error
	select {
	case err = <-exited:
	case <-time.After(5 * time.Second):
		if err := legacyconsole.SendKey('C', 0x03, leftCtrl); err != nil {
			t.Fatal(err)
		}
		select {
		case err = <-exited:
		case <-time.After(10 * time.Second):
			dumpScreen(t, screen)
			t.Fatal("the TUI did not exit on Ctrl+C within 15 s")
		}
	}
	if err != nil {
		dumpScreen(t, screen)
		t.Fatalf("crush exited with %v, want exit code 0", err)
	}
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	// The backend's own account of the run: it restored the console.
	log, err := os.ReadFile(filepath.Join(dir, "legacy-console.log"))
	var restoreErr error
	if err != nil || !strings.Contains(string(log), "restore: done, err <nil>") {
		restoreErr = fmt.Errorf("no clean restore in the backend log: %v\n%s", err, log)
	}
	t.Logf("legacy console log:\n%s", log)

	// After the exit the user's console is back: Crush prints its exit
	// banner (logo and thanks) to stdout, which is the user's own buffer,
	// and the TUI's dialog is gone with the alternate screen.
	after := waitForScreen(t, 5*time.Second, func(rows []string) bool {
		return screenHas(rows, "Thanks for using Crush") && !screenHas(rows, "initialize this project")
	})
	if !screenHas(after, "Thanks for using Crush") || screenHas(after, "initialize this project") {
		dumpScreen(t, after)
		t.Fatalf("after the exit the user's console does not show the exit banner cleanly; %v", restoreErr)
	}
	if rows, err := origConsole.Text(); err != nil || !screenHas(rows, "Thanks for using Crush") {
		dumpScreen(t, rows)
		t.Fatal("the exit banner is not on the user's own buffer")
	}
}

// TestTUIONAModernConsole: where the console accepts VT modes, or the
// backend is switched off, the interface runs the program's own terminal
// path and the backend stays out: it is opened, reports a modern console
// and never attaches.
func TestTUIOnAModernConsole(t *testing.T) {
	for _, exe := range crushBinaries(t) {
		for _, mode := range []string{"off", ""} {
			name := archName(exe) + "/mode=" + mode
			if mode == "" {
				name = archName(exe) + "/mode=auto"
			}
			t.Run(name, func(t *testing.T) { testTUIOnAModernConsole(t, exe, mode) })
		}
	}
}

func testTUIOnAModernConsole(t *testing.T, exe, mode string) {
	ownConsole(t, 100, 30)
	dir := t.TempDir()
	cmd, exited, _ := startCrushMode(t, exe, dir, "http://127.0.0.1:8080/v1", mode, true)
	screenCh := make(chan []string, 1)
	go func() { screenCh <- waitForScreen(t, 60*time.Second, looksLikeTUI) }()
	select {
	case screen := <-screenCh:
		if !looksLikeTUI(screen) {
			dumpScreen(t, screen)
			t.Fatal("the TUI never drew its screen on the modern console")
		}
	case err := <-exited:
		dumpScreen(t, mustScreen(t))
		t.Fatalf("crush exited before drawing the TUI: %v", err)
	}
	// Two presses, as in the legacy test: the first may only dismiss a
	// notice.
	if err := legacyconsole.SendKey('C', 0x03, leftCtrl); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		if err := legacyconsole.SendKey('C', 0x03, leftCtrl); err != nil {
			t.Fatal(err)
		}
	}
	if err := waitExit(t, cmd, exited, 20*time.Second); err != nil {
		t.Fatalf("on the modern console: %v", err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "legacy-console.log"))
	if err != nil {
		t.Fatalf("the backend was not even consulted: %v", err)
	}
	text := string(log)
	if !strings.Contains(text, "console mode modern") {
		t.Fatalf("detection did not report a modern console:\n%s", text)
	}
	if strings.Contains(text, "attach:") || strings.Contains(text, "restore:") {
		t.Fatalf("the backend attached on a modern console:\n%s", text)
	}
}
