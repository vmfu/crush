//go:build windows

package legacyconsole

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
)

// TestStreamProbe: Stream engages only when the process's stdout is the
// console; a child test binary is run once with a pipe and once on the
// test's console and reports what it saw.
func TestStreamProbe(t *testing.T) {
	if os.Getenv("LEGACY_STREAM_PROBE") == "1" {
		w := Stream(os.Getenv)
		t.Logf("stdout is console: %v, stream writer: %v", StdoutIsConsole(), w != nil)
		return
	}
	t.Setenv("LEGACY_CONSOLE", "force")
	for _, tc := range []struct {
		name      string
		onConsole bool
	}{
		{"pipe", false},
		{"file", false},
		{"console", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=TestStreamProbe", "-test.v")
			cmd.Env = append(os.Environ(), "LEGACY_STREAM_PROBE=1", "LEGACY_CONSOLE=force")
			if tc.onConsole {
				requireConsole(t)
				in, err := OpenInput()
				if err != nil {
					t.Fatal(err)
				}
				o, err := OpenOutput()
				if err != nil {
					t.Fatal(err)
				}
				// The os.Files own the handles and are their only closers.
				inFile := os.NewFile(uintptr(in), "CONIN$")
				outFile := os.NewFile(uintptr(o), "CONOUT$")
				t.Cleanup(func() { inFile.Close(); outFile.Close() })
				cmd.Stdin = inFile
				cmd.Stdout = outFile
			}
			var piped bytes.Buffer
			log, _ := os.CreateTemp(t.TempDir(), "probe-*.txt")
			if tc.onConsole {
				// The probe's own report goes to a file; the child's stdout is the console.
				cmd.Stderr = log
			} else if tc.name == "pipe" {
				// stdout an anonymous pipe (what os/exec makes for a buffer), stderr the file
				cmd.Stdout = &piped
				cmd.Stderr = log
			} else {
				cmd.Stdout = log
				cmd.Stderr = log
			}
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			log.Close()
			data, _ := os.ReadFile(log.Name())
			t.Logf("%s: piped %q, file %s", tc.name, piped.String(), data)
		})
	}
}
