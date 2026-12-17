//go:build windows

package legacyconsole

import (
	"context"
	"io"
	"sync"
	"time"
)

// Console is the legacy backend for one terminal program: the alternate
// screen, the key reader, the output writer and a resize pump. The program
// hands Input to its terminal library as the input, Output as the output,
// starts with Size and forwards every value of Resizes as a resize.
type Console struct {
	screen *Screen
	input  *Reader
	writer *Writer
}

// Open attaches the legacy backend when the console needs it. It returns nil
// when the console is modern (nothing to translate) or when there is no
// console at all. An error means the console is legacy but could not be
// taken over; the program should then run without the backend.
func Open(getenv func(string) string) (*Console, error) {
	mode := Detect(getenv)
	logf("open: console mode %v", mode)
	if mode != ModeLegacy {
		return nil, nil
	}
	screen, err := Attach()
	if err != nil {
		return nil, err
	}
	input, err := OpenReader()
	if err != nil {
		logf("open: input reader failed: %v", err)
		screen.Restore()
		return nil, err
	}
	logf("open: attached, screen %dx%d", screen.w, screen.h)
	writer, err := screen.Writer()
	if err != nil {
		input.Close()
		screen.Restore()
		return nil, err
	}
	return &Console{screen: screen, input: input, writer: writer}, nil
}

// Input is the key reader: xterm sequences decoded from console records.
func (c *Console) Input() io.Reader { return c.input }

// Output is the screen writer: ANSI sequences turned into console calls.
func (c *Console) Output() io.Writer { return c.writer }

// Size returns the screen size.
func (c *Console) Size() (width, height int) { return c.screen.Size() }

// Resizes reports the screen size whenever it changes: on the console's own
// size events and, four times a second, on window changes the console does
// not report. It ends when ctx is done.
func (c *Console) Resizes(ctx context.Context) <-chan [2]int {
	sizes := make(chan [2]int, 1)
	go func() {
		defer close(sizes)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-c.input.SizeChanges():
			case <-ticker.C:
			}
			w, h, changed, err := c.screen.Sync()
			if err != nil || !changed {
				continue
			}
			select {
			case sizes <- [2]int{w, h}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return sizes
}

// Close restores the user's console and stops the reader. It is safe to
// call more than once.
func (c *Console) Close() error {
	c.input.Close()
	return c.screen.Restore()
}

// Stream returns a writer for plain console output in legacy mode: the
// user's own buffer, at the console cursor, ANSI turned into console calls.
// It returns nil when the console is modern. Every caller gets the same
// writer, so that their cursor positions agree.
func Stream(getenv func(string) string) io.Writer {
	streamOnce.Do(func() {
		console := StdoutIsConsole()
		logf("stream: console mode %v, stdout is console %v", Detect(getenv), console)
		if Detect(getenv) != ModeLegacy || !console {
			// Redirected output (a file, a pipe) carries no terminal
			// protocol on a legacy console: the color profile there is
			// already NoTTY, so plain text flows to the redirect untouched.
			return
		}
		out, err := OpenOutput()
		if err != nil {
			return
		}
		wr, err := NewWriter(out)
		if err != nil {
			out.Close()
			return
		}
		logf("stream: writer on handle %d", out)
		stream = wr
	})
	if stream == nil {
		return nil
	}
	return stream
}

// StreamOr is Stream with a fallback for modern consoles.
func StreamOr(getenv func(string) string, fallback io.Writer) io.Writer {
	if wr := Stream(getenv); wr != nil {
		return wr
	}
	return fallback
}

var (
	streamOnce sync.Once
	stream     *Writer
)
