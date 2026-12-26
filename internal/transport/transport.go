// Package transport carries print jobs to a printer over Bluetooth LE,
// classic Bluetooth, or a file such as /dev/usb/lp0.
package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"labelprint/internal/phomemo"
)

// Conn is an open link to a printer.
type Conn interface {
	Write([]byte) error
	// Chunk is the largest single write in bytes. Zero means the link has its
	// own flow control: no splitting, no pauses, no replies.
	Chunk() int
	Replies() <-chan []byte // closed if the link drops
	Close() error
}

const chunkPause = 20 * time.Millisecond

var errDropped = errors.New("the printer disconnected")

// Send runs a print job. confirmed is false if the printer never reported
// finishing, which is normal for models that do not report it.
func Send(ctx context.Context, c Conn, steps []phomemo.Step, progress func(sent, total int)) (confirmed bool, err error) {
	total, sent := 0, 0
	for _, s := range steps {
		total += len(s.Data)
	}
	paced := c.Chunk() > 0
	for _, s := range steps {
		if s.Reply > 0 || s.Done > 0 {
			drain(c)
		}
		for data := s.Data; len(data) > 0; {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			n := len(data)
			if paced {
				n = min(n, c.Chunk())
			}
			if err := c.Write(data[:n]); err != nil {
				return false, fmt.Errorf("after %d of %d bytes: %w", sent, total, err)
			}
			data, sent = data[n:], sent+n
			if progress != nil {
				progress(sent, total)
			}
			if paced && len(s.Data) > c.Chunk() {
				time.Sleep(chunkPause)
			}
		}
		if !paced {
			continue
		}
		time.Sleep(s.Delay)
		if s.Reply > 0 {
			if _, err := collect(ctx, c, s.Reply, func(b []byte) (bool, error) { return len(b) > 0, nil }); err != nil {
				return false, err
			}
		}
		if s.Done > 0 {
			if confirmed, err = collect(ctx, c, s.Done, phomemo.Finished); err != nil {
				return confirmed, err
			}
		}
	}
	return confirmed, nil
}

func drain(c Conn) {
	for {
		select {
		case _, ok := <-c.Replies():
			if !ok {
				return
			}
		default:
			return
		}
	}
}

// collect gathers replies until stop is satisfied or time runs out.
func collect(ctx context.Context, c Conn, wait time.Duration, stop func([]byte) (bool, error)) (bool, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var got []byte
	for {
		select {
		case b, ok := <-c.Replies():
			if !ok {
				return false, errDropped
			}
			got = append(got, b...)
			if done, err := stop(got); done {
				return err == nil, err
			}
		case <-timer.C:
			return false, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// Ask sends a query and returns the first reply, or nil if there is none.
func Ask(ctx context.Context, c Conn, query []byte, wait time.Duration) ([]byte, error) {
	drain(c)
	if err := c.Write(query); err != nil {
		return nil, err
	}
	var reply []byte
	_, err := collect(ctx, c, wait, func(b []byte) (bool, error) { reply = b; return true, nil })
	return reply, err
}

type fileConn struct{ io.WriteCloser }

// OpenFile writes jobs to a device such as /dev/usb/lp0, or saves them to an
// ordinary file.
func OpenFile(path string) (Conn, error) {
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if st, err := os.Stat(path); err == nil && !st.Mode().IsRegular() {
		flags = os.O_WRONLY
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return nil, err
	}
	return fileConn{f}, nil
}

func (f fileConn) Write(b []byte) error   { _, err := f.WriteCloser.Write(b); return err }
func (f fileConn) Chunk() int             { return 0 }
func (f fileConn) Replies() <-chan []byte { return nil }
