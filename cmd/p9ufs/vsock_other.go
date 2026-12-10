//go:build !windows && !linux

package main

import (
	"fmt"
	"net"
	"runtime"
)

// vsockListen is unavailable outside Windows and Linux.
func vsockListen(port uint32) (net.Listener, error) {
	return nil, fmt.Errorf("vsock: not supported on %s (port %d)", runtime.GOOS, port)
}

// vsockDial is unavailable outside Windows and Linux.
func vsockDial(port uint32) (net.Conn, error) {
	return nil, fmt.Errorf("vsock: not supported on %s (port %d)", runtime.GOOS, port)
}
