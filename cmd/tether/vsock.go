package main

import (
	"errors"
	"fmt"
	"math"
	"net"
)

// errUsage signals that the caller should print Usage and exit 0.
// It preserves the historical no-args/many-args behavior of tether.
var errUsage = errors.New("usage")

// listenConfig is the resolved bind configuration for tether.
type listenConfig struct {
	// network is "tcp", "unix", or "vsock".
	network string
	// address is the positional <bind-addr:port> (tcp/unix only).
	address string
	// vsockPort is the AF_VSOCK port (vsock only). The ServiceID follows
	// the VsockServiceID convention; the VMID is the wildcard.
	vsockPort uint32
}

// resolveListen maps flags plus positional args to a listenConfig without
// touching the network, so it is unit-testable on every platform.
//
//   - unixMode + vsockPort 0 + 1 arg  -> unix listen on the arg.
//   - !unixMode + vsockPort 0 + 1 arg -> TCP listen on the arg.
//   - !unixMode + vsockPort != 0      -> vsock listen, no arg allowed.
//   - 0/2+ args in tcp/unix mode      -> errUsage (Usage + exit 0).
func resolveListen(unixMode bool, vsockPort uint, args []string) (listenConfig, error) {
	if unixMode && vsockPort != 0 {
		return listenConfig{}, errors.New("tether: -unix and -vsock are mutually exclusive")
	}
	if vsockPort != 0 {
		if len(args) != 0 {
			return listenConfig{}, fmt.Errorf("tether: -vsock takes no address argument (%d given); the service comes from the -vsock value", len(args))
		}
		if uint64(vsockPort) > math.MaxUint32 {
			return listenConfig{}, fmt.Errorf("tether: -vsock port %d out of range (max %d)", vsockPort, uint64(math.MaxUint32))
		}
		return listenConfig{network: "vsock", vsockPort: uint32(vsockPort)}, nil
	}
	if len(args) != 1 {
		return listenConfig{}, errUsage
	}
	if unixMode {
		return listenConfig{network: "unix", address: args[0]}, nil
	}
	return listenConfig{network: "tcp", address: args[0]}, nil
}

// listenTCPUnix binds the historical TCP/unix path. vsock branches to
// vsockListen (per-OS file) instead; Serve accepts any net.Listener.
func listenTCPUnix(network, address string) (net.Listener, error) {
	return net.Listen(network, address)
}
