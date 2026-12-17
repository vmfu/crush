//go:build windows

package crushtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/legacyconsole"
)

// TestAlternateScreenAcrossProcesses: a child process takes the alternate
// screen in the test's console and exits; afterwards no alternate content
// is left on the user's console, whether the child restored it or not (an
// unrestored screen buffer dies with its last handle).
func TestAlternateScreenAcrossProcesses(t *testing.T) {
	if mode := os.Getenv("CRUSHWIN7_EXPERIMENT_CHILD"); mode != "" {
		c, err := legacyconsole.Open(os.Getenv)
		if err != nil || c == nil {
			t.Fatalf("open: %v %v", c, err)
		}
		c.Output().Write([]byte("ALTERNATE"))
		time.Sleep(300 * time.Millisecond)
		if mode == "restore" {
			if err := c.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
		}
		os.Exit(0)
	}
	ownConsole(t, 60, 20)
	for _, mode := range []string{"restore", "norestore"} {
		cmd := exec.Command(os.Args[0], "-test.run=TestAlternateScreenAcrossProcesses", "-test.v")
		cmd.Env = append(os.Environ(), "CRUSHWIN7_EXPERIMENT_CHILD="+mode, "LEGACY_CONSOLE=force")
		in, _ := legacyconsole.OpenInput()
		inFile := os.NewFile(uintptr(in), "CONIN$") // owns the handle; its only closer
		cmd.Stdin = inFile
		logPath := filepath.Join(t.TempDir(), "child.txt")
		log, _ := os.Create(logPath)
		cmd.Stdout = log
		cmd.Stderr = log
		err := cmd.Run()
		log.Close()
		childOut, _ := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("%s: child: %v. child output: %s", mode, err, childOut)
		}
		rows, _ := legacyconsole.ReadScreen()
		if screenHas(rows, "ALTERNATE") {
			t.Fatalf("%s: the alternate screen's text is still on the console after the child exited", mode)
		}
	}
}
