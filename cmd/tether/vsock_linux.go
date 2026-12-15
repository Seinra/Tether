//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// vsockAddr is an AF_VSOCK endpoint. Port follows the same numbering as
// the VsockServiceID convention (Data1 = port); CID_ANY on a listener is
// the wildcard equivalent of the Hyper-V VMID wildcard.
type vsockAddr struct {
	cid  uint32
	port uint32
}

func (a *vsockAddr) Network() string { return "vsock" }

func (a *vsockAddr) String() string { return fmt.Sprintf("%d:%d", a.cid, a.port) }

// errVsockNoDeadline reports deadline use on AF_VSOCK conns, which carry
// blocking fds with no poller integration.
var errVsockNoDeadline = errors.New("vsock: deadlines not supported")

type vsockListener struct {
	fd     int
	addr   *vsockAddr
	closed atomic.Bool
}

func (l *vsockListener) Addr() net.Addr { return l.addr }

func (l *vsockListener) Accept() (net.Conn, error) {
	for {
		if l.closed.Load() {
			return nil, &net.OpError{Op: "accept", Net: "vsock", Addr: l.addr, Err: net.ErrClosed}
		}
		nfd, sa, err := unix.Accept(l.fd)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			if l.closed.Load() {
				err = net.ErrClosed
			}
			return nil, &net.OpError{Op: "accept", Net: "vsock", Addr: l.addr, Err: err}
		}
		vm, ok := sa.(*unix.SockaddrVM)
		if !ok {
			_ = unix.Close(nfd)
			return nil, &net.OpError{Op: "accept", Net: "vsock", Addr: l.addr, Err: unix.EAFNOSUPPORT}
		}
		return &vsockConn{
			fd:     nfd,
			local:  l.addr,
			remote: &vsockAddr{cid: vm.CID, port: vm.Port},
		}, nil
	}
}

func (l *vsockListener) Close() error {
	if l.closed.Swap(true) {
		return &net.OpError{Op: "close", Net: "vsock", Addr: l.addr, Err: net.ErrClosed}
	}
	return unix.Close(l.fd)
}

type vsockConn struct {
	fd            int
	local, remote *vsockAddr
	closed        atomic.Bool
}

func (c *vsockConn) read(fd int, p []byte) (int, error) {
	for {
		n, err := unix.Read(fd, p)
		if err == unix.EINTR {
			continue
		}
		return n, err
	}
}

func (c *vsockConn) Read(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, &net.OpError{Op: "read", Net: "vsock", Source: c.local, Addr: c.remote, Err: net.ErrClosed}
	}
	n, err := c.read(c.fd, p)
	if err != nil {
		return 0, &net.OpError{Op: "read", Net: "vsock", Source: c.local, Addr: c.remote, Err: err}
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (c *vsockConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, &net.OpError{Op: "write", Net: "vsock", Source: c.local, Addr: c.remote, Err: net.ErrClosed}
	}
	wrote := 0
	for len(p) > 0 {
		n, err := unix.Write(c.fd, p)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return wrote, &net.OpError{Op: "write", Net: "vsock", Source: c.local, Addr: c.remote, Err: err}
		}
		wrote += n
		p = p[n:]
	}
	return wrote, nil
}

func (c *vsockConn) Close() error {
	if c.closed.Swap(true) {
		return &net.OpError{Op: "close", Net: "vsock", Source: c.local, Addr: c.remote, Err: net.ErrClosed}
	}
	return unix.Close(c.fd)
}

func (c *vsockConn) LocalAddr() net.Addr  { return c.local }
func (c *vsockConn) RemoteAddr() net.Addr { return c.remote }

func (c *vsockConn) SetDeadline(time.Time) error      { return errVsockNoDeadline }
func (c *vsockConn) SetReadDeadline(time.Time) error  { return errVsockNoDeadline }
func (c *vsockConn) SetWriteDeadline(time.Time) error { return errVsockNoDeadline }

// vsockListen binds CID_ANY + port on AF_VSOCK (Linux guests/hosts).
func vsockListen(port uint32) (net.Listener, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, &net.OpError{Op: "listen", Net: "vsock", Addr: &vsockAddr{cid: unix.VMADDR_CID_ANY, port: port}, Err: err}
	}
	addr := &vsockAddr{cid: unix.VMADDR_CID_ANY, port: port}
	sa := &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port}
	if err := unix.Bind(fd, sa); err != nil {
		_ = unix.Close(fd)
		return nil, &net.OpError{Op: "listen", Net: "vsock", Addr: addr, Err: err}
	}
	if err := unix.Listen(fd, 16); err != nil {
		_ = unix.Close(fd)
		return nil, &net.OpError{Op: "listen", Net: "vsock", Addr: addr, Err: err}
	}
	return &vsockListener{fd: fd, addr: addr}, nil
}

// vsockDial connects to the local-partition endpoint for port.
func vsockDial(port uint32) (net.Conn, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	remote := &vsockAddr{cid: unix.VMADDR_CID_LOCAL, port: port}
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: "vsock", Addr: remote, Err: err}
	}
	sa := &unix.SockaddrVM{CID: unix.VMADDR_CID_LOCAL, Port: port}
	if err := unix.Connect(fd, sa); err != nil {
		_ = unix.Close(fd)
		return nil, &net.OpError{Op: "dial", Net: "vsock", Addr: remote, Err: err}
	}
	return &vsockConn{fd: fd, local: &vsockAddr{cid: unix.VMADDR_CID_ANY, port: 0}, remote: remote}, nil
}
