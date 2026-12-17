//go:build !windows

package legacyconsole

import (
	"context"
	"io"
)

// Elsewhere than Windows the terminal protocol needs no translation: Open
// reports that there is nothing to do, the stream writers are the program's
// own. The names exist so that the callers compile unchanged.

// EnvVar, LogVar and TraceVar name the switches the Windows backend reads.
const (
	EnvVar   = "LEGACY_CONSOLE"
	LogVar   = "LEGACY_CONSOLE_LOG"
	TraceVar = "LEGACY_CONSOLE_TRACE"
)

// Mode is the console backend a terminal program would take.
type Mode int

const (
	ModeModern Mode = iota
	ModeLegacy
)

// String names the mode.
func (m Mode) String() string {
	if m == ModeLegacy {
		return "legacy"
	}
	return "modern"
}

// Console is the legacy backend of one terminal program; there is none
// here.
type Console struct{}

// Open reports that the console needs no backend.
func Open(func(string) string) (*Console, error) { return nil, nil }

// Input is the key reader.
func (c *Console) Input() io.Reader { return nil }

// Output is the screen writer.
func (c *Console) Output() io.Writer { return nil }

// Size returns the screen size.
func (c *Console) Size() (width, height int) { return 0, 0 }

// Resizes never reports a resize.
func (c *Console) Resizes(context.Context) <-chan [2]int { return nil }

// Close does nothing.
func (c *Console) Close() error { return nil }

// Detect always reports a modern console.
func Detect(func(string) string) Mode { return ModeModern }

// Stream always reports that no writer is needed.
func Stream(func(string) string) io.Writer { return nil }

// StreamOr returns the fallback.
func StreamOr(_ func(string) string, fallback io.Writer) io.Writer { return fallback }
