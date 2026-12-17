//go:build windows

package legacyconsole

import (
	"errors"
	"sync"
	"syscall"
	"time"
)

// errConnClosed is returned by operations on a conn whose handle was closed.
var errConnClosed = errors.New("legacyconsole: console handle closed")

// isBroken reports whether err is the console's "no process is on the other
// end of the pipe" (ERROR_PIPE_NOT_CONNECTED, 233): the screen buffer's
// connection to conhost is gone. It appears right after a console is
// created or resized while conhost is still updating its window; the old
// handle stays dead, a fresh handle to CONOUT$ works again after a moment.
func isBroken(err error) bool { return errors.Is(err, syscall.Errno(233)) }

// brokenCheck decides whether an error means a broken screen buffer; tests
// replace it to drive the recovery paths of Screen deterministically.
var brokenCheck = isBroken

// conn is a handle to the console's active screen buffer that replaces
// itself when the connection breaks. A Screen and its Writer share one.
type conn struct {
	mu         sync.Mutex
	h          Handle
	reopen     func() (Handle, error)
	generation uint64 // bumped on every reopened handle
}

// newConn wraps h; reopen supplies a fresh handle when the connection
// breaks, or is nil when the handle is all there is (a private test buffer).
func newConn(h Handle, reopen func() (Handle, error)) *conn {
	return &conn{h: h, reopen: reopen}
}

const (
	retryDelay    = 20 * time.Millisecond
	retryAttempts = 100 // two seconds in total
)

// do runs op on the current handle. On a broken connection it waits and
// tries again with a fresh handle, up to retryAttempts times.
func (c *conn) do(op func(Handle) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	for attempt := 0; ; attempt++ {
		if c.h == 0 {
			return errConnClosed
		}
		err = op(c.h)
		if err == nil || !isBroken(err) || attempt >= retryAttempts || c.reopen == nil {
			return err
		}
		time.Sleep(retryDelay)
		logf("retry %d: %v (handle %d)", attempt+1, err, c.h)
		if h, rerr := c.reopen(); rerr == nil {
			c.h = h
			c.generation++
			logf("reopened: new handle %d", h)
		} else {
			logf("reopen failed: %v", rerr)
		}
	}
}

// doOnce runs op on the current handle once, without retries.
func (c *conn) doOnce(op func(Handle) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.h == 0 {
		return errConnClosed
	}
	return op(c.h)
}

// replace swaps the handle (and the way to reopen it) under the same conn,
// so that every Writer holding the conn follows to the new buffer.
func (c *conn) replace(h Handle, reopen func() (Handle, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.h = h
	c.reopen = reopen
	c.generation++
}

// handle returns the current handle without going through do: for callers
// that need the raw value.
func (c *conn) handle() Handle {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.h
}

// close closes the current handle and makes the conn unusable.
func (c *conn) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.h == 0 {
		return nil
	}
	h := c.h
	c.h = 0
	c.reopen = nil
	return h.Close()
}
