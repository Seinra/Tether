//go:build windows

package main

import (
	"errors"
	"math/rand"
	"net"
	"os"
	"testing"

	winio "github.com/Microsoft/go-winio"
	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/tether"
	"golang.org/x/sys/windows"
)

// skipIfNoHvsock skips the test when the host has no AF_HYPERV stack.
// Any other bind failure is a real test failure.
func skipIfNoHvsock(t *testing.T) {
	t.Helper()
	addr := &winio.HvsockAddr{
		VMID:      winio.HvsockGUIDWildcard(),
		ServiceID: winio.VsockServiceID(rand.Uint32()),
	}
	l, err := winio.ListenHvsock(addr)
	if err == nil {
		_ = l.Close()
		return
	}
	if errors.Is(err, windows.WSAEAFNOSUPPORT) ||
		errors.Is(err, windows.WSAEPROTONOSUPPORT) ||
		errors.Is(err, windows.WSAESOCKTNOSUPPORT) {
		t.Skipf("AF_HYPERV not available on this host: %v", err)
	}
	t.Fatalf("AF_HYPERV probe bind failed: %v", err)
}

// freeVsockPort returns a port whose wildcard ServiceID currently binds.
func freeVsockPort(t *testing.T) uint32 {
	t.Helper()
	for i := 0; i < 16; i++ {
		port := rand.Uint32()
		l, err := vsockListen(port)
		if err == nil {
			_ = l.Close()
			return port
		}
		if !errors.Is(err, windows.WSAEADDRINUSE) {
			t.Fatalf("vsockListen probe: %v", err)
		}
	}
	t.Fatal("no free vsock ServiceID after 16 tries")
	return 0
}

// skipIfNoVsockTransport is the cross-platform skip probe used by the shared
// rename-stress harness (vsock_stress_test.go).
func skipIfNoVsockTransport(t *testing.T) {
	t.Helper()
	skipIfNoHvsock(t)
}

// TestVsockRenameStressCount is the L8 regression lock: concurrent
// create/write/rename-replace/readback cycles over AF_HYPERV loopback with
// exact file-set accounting. ANY stray file or unexpected rename ENOENT
// fails the test. Knobs: VSOCK_STRESS_WORKERS (8), VSOCK_STRESS_SECONDS
// (30), VSOCK_STRESS_PAYLOAD (67), VSOCK_STRESS_MSIZE (0=default),
// VSOCK_STRESS_SHARED (0/1).
func TestVsockRenameStressCount(t *testing.T) {
	skipIfNoVsockTransport(t)
	port := freeVsockPort(t)
	l, err := vsockListen(port)
	if err != nil {
		t.Fatalf("vsockListen: %v", err)
	}
	dir := t.TempDir()
	runRenameWorkload(t, l, dir, func() (net.Conn, error) {
		return vsockDial(port)
	}, loadVsockStressConfig(t))
}

// TestVsockBindFreeAndOccupied is S3: a free ServiceID binds, and rebinding
// the occupied one fails with EADDRINUSE.
func TestVsockBindFreeAndOccupied(t *testing.T) {
	skipIfNoHvsock(t)
	port := freeVsockPort(t)

	l1, err := vsockListen(port)
	if err != nil {
		t.Fatalf("bind free ServiceID (port %d): %v", port, err)
	}
	defer func() { _ = l1.Close() }()
	if l1.Addr() == nil {
		t.Fatal("listener Addr is nil")
	}

	l2, err := vsockListen(port)
	if err == nil {
		_ = l2.Close()
		t.Fatalf("rebind occupied ServiceID (port %d): expected EADDRINUSE, got nil", port)
	}
	if !errors.Is(err, windows.WSAEADDRINUSE) {
		t.Fatalf("rebind occupied ServiceID: err = %v, want WSAEADDRINUSE", err)
	}

	// Evidence probe (no assert): the real server9p ServiceID from S2 should
	// report EADDRINUSE wherever that endpoint is live.
	realAddr := &winio.HvsockAddr{
		VMID:      winio.HvsockGUIDWildcard(),
		ServiceID: winio.VsockServiceID(0x0000b6a6),
	}
	if lr, err := winio.ListenHvsock(realAddr); err != nil {
		t.Logf("server9p ServiceID 0000b6a6-...: EADDRINUSE=%v (%v)",
			errors.Is(err, windows.WSAEADDRINUSE), err)
	} else {
		_ = lr.Close()
		t.Logf("server9p ServiceID 0000b6a6-...: free on this host (endpoint not live)")
	}
}

// TestVsockEndToEnd is S4: wildcard listen + same-partition dial, then
// Tversion (via NewClient) plus a rename over AF_HYPERV.
func TestVsockEndToEnd(t *testing.T) {
	skipIfNoHvsock(t)
	port := freeVsockPort(t)

	l, err := vsockListen(port)
	if err != nil {
		t.Fatalf("vsockListen: %v", err)
	}
	defer func() { _ = l.Close() }()

	dir := t.TempDir()
	srv := tether.NewServer(localfs.Attacher(dir))
	go func() { _ = srv.Serve(l) }()

	conn, err := vsockDial(port)
	if err != nil {
		t.Fatalf("vsockDial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// NewClient performs the Tversion exchange.
	cli, err := tether.NewClient(conn)
	if err != nil {
		t.Fatalf("NewClient (Tversion): %v", err)
	}
	defer func() { _ = cli.Close() }()

	root, err := cli.Attach("/")
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	// N.B. client Create rebinds the fid to the new file (see File.Create),
	// so create through a sacrificial attach and keep root as the directory.
	mk, err := cli.Attach("/")
	if err != nil {
		t.Fatalf("Attach for create: %v", err)
	}

	const (
		oldName = "e2e-before.txt"
		newName = "e2e-after.txt"
		content = "vsock e2e payload"
	)
	f, _, _, err := mk.Create(oldName, tether.ReadWrite, 0o644, tether.NoUID, tether.NoGID)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := f.WriteAt([]byte(content), 0); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if err := f.Rename(root, newName); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Read back through 9P to prove the rename is visible on the wire.
	_, back, err := root.Walk([]string{newName})
	if err != nil {
		t.Fatalf("Walk renamed: %v", err)
	}
	if _, _, err := back.Open(tether.ReadOnly); err != nil {
		t.Fatalf("Open renamed: %v", err)
	}
	buf := make([]byte, len(content))
	if _, err := back.ReadAt(buf, 0); err != nil {
		t.Fatalf("ReadAt renamed: %v", err)
	}
	if string(buf) != content {
		t.Fatalf("9P readback = %q, want %q", buf, content)
	}
	if err := back.Close(); err != nil {
		t.Fatalf("Close renamed: %v", err)
	}

	got, err := os.ReadFile(dir + string(os.PathSeparator) + newName)
	if err != nil {
		t.Fatalf("ReadFile after rename: %v", err)
	}
	if string(got) != content {
		t.Fatalf("renamed content = %q, want %q", got, content)
	}
	if _, err := os.Stat(dir + string(os.PathSeparator) + oldName); !os.IsNotExist(err) {
		t.Fatalf("old name still present: %v", err)
	}
}
