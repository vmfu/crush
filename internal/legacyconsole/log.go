//go:build windows

package legacyconsole

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// LogVar names the environment variable that turns on the diagnostic log:
// a file path. The log records the backend's steps (attach, replacements,
// restores, errors) the way a workplace report needs them.
const LogVar = "LEGACY_CONSOLE_LOG"

// TraceVar turns on the trace in the same file: every byte stream the
// Writer receives, escaped, to see exactly what a program sent.
const TraceVar = "LEGACY_CONSOLE_TRACE"

var (
	logOnce sync.Once
	logMu   sync.Mutex
	logFile io.WriteCloser
	trace   bool
)

// logf appends a line to the diagnostic log when LogVar names a file.
func logf(format string, args ...any) {
	logOnce.Do(func() {
		if path := os.Getenv(LogVar); path != "" {
			if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				logFile = f
			}
		}
		trace = os.Getenv(TraceVar) != ""
	})
	if logFile == nil {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Fprintf(logFile, "%s: %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...))
}

// tracing reports whether the byte trace is on.
func tracing() bool {
	logOnce.Do(func() {
		if path := os.Getenv(LogVar); path != "" {
			if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				logFile = f
			}
		}
		trace = os.Getenv(TraceVar) != ""
	})
	logMu.Lock()
	defer logMu.Unlock()
	return trace
}

const hexDigits = "0123456789abcdef"

// escape renders bytes for the trace: printable bytes as they are, ESC
// sequences as ESC, the line controls as text, other control bytes as
// xNN.
func escape(p []byte) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == 0x1b:
			b.WriteString("ESC")
		case c == '\n':
			b.WriteString("\\n")
		case c == '\r':
			b.WriteString("\\r")
		case c < 0x20 || c == 0x7f:
			b.WriteString("\\x")
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&15])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
