//go:build windows

package main

import (
	"context"
	"net"
	"time"

	winio "github.com/Microsoft/go-winio"
)

// vsockListen binds VMID-wildcard + VsockServiceID(port) on AF_HYPERV.
// The wildcard accepts connections from every partition; guests address
// this endpoint through the VsockServiceID convention, i.e. the template
// GUID 00000000-facb-11e6-bd58-64006a7986d3 with Data1 = port.
func vsockListen(port uint32) (net.Listener, error) {
	return winio.ListenHvsock(&winio.HvsockAddr{
		VMID:      winio.HvsockGUIDWildcard(),
		ServiceID: winio.VsockServiceID(port),
	})
}

// vsockDial connects to the local-partition endpoint for port. The server
// half listens on the wildcard VMID; the loopback VMID addresses the same
// partition back.
func vsockDial(port uint32) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return winio.Dial(ctx, &winio.HvsockAddr{
		VMID:      winio.HvsockGUIDLoopback(),
		ServiceID: winio.VsockServiceID(port),
	})
}
