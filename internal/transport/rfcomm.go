package transport

import (
	"fmt"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

type rfcomm struct {
	fd      int
	replies chan []byte
}

// OpenRFCOMM connects over classic Bluetooth (serial port, channel 1).
func OpenRFCOMM(addr string) (Conn, error) {
	mac, err := net.ParseMAC(addr)
	if err != nil || len(mac) != 6 {
		return nil, fmt.Errorf("bad Bluetooth address %q", addr)
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, unix.BTPROTO_RFCOMM)
	if err != nil {
		return nil, fmt.Errorf("classic Bluetooth: %w", err)
	}
	sa := &unix.SockaddrRFCOMM{Channel: 1}
	for i, b := range mac {
		sa.Addr[5-i] = b // little-endian
	}
	err = unix.Connect(fd, sa)
	for try := 0; err == unix.EBUSY && try < 5; try++ {
		time.Sleep(time.Second) // an earlier connection is still closing
		err = unix.Connect(fd, sa)
	}
	if err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("classic Bluetooth: %w", err)
	}
	c := &rfcomm{fd: fd, replies: make(chan []byte, 64)}
	go func() {
		defer close(c.replies)
		for {
			buf := make([]byte, 256)
			n, err := unix.Read(fd, buf)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n <= 0 {
				return
			}
			select {
			case c.replies <- buf[:n]:
			default: // nobody is reading; status chatter can be dropped
			}
		}
	}()
	return c, nil
}

func (c *rfcomm) Write(b []byte) error {
	for len(b) > 0 {
		n, err := unix.Write(c.fd, b)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (c *rfcomm) Chunk() int             { return 128 }
func (c *rfcomm) Replies() <-chan []byte { return c.replies }
func (c *rfcomm) Close() error {
	_ = unix.Shutdown(c.fd, unix.SHUT_RDWR) // wakes the reader
	return unix.Close(c.fd)
}
