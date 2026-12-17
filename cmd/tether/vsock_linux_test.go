//go:build linux

package main

import (
	"errors"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/tether"
	"golang.org/x/sys/unix"
)

func isVsockUnsupported(err error) bool {
	return errors.Is(err, unix.EAFNOSUPPORT) ||
		errors.Is(err, unix.EPROTONOSUPPORT) ||
		errors.Is(err, unix.EPROTOTYPE) ||
		errors.Is(err, unix.ENODEV) ||
		errors.Is(err, unix.ENOENT)
}

// skipIfNoVsock skips the test when the host has no AF_VSOCK stack.
func skipIfNoVsock(t *testing.T) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	if err != nil {
		if isVsockUnsupported(err) {
			t.Skipf("AF_VSOCK not available on this host: %v", err)
		}
		t.Fatalf("AF_VSOCK probe socket failed: %v", err)
	}
	_ = unix.Close(fd)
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
		if !errors.Is(err, unix.EADDRINUSE) {
			t.Fatalf("vsockListen probe: %v", err)
		}
	}
	t.Fatal("no free vsock port after 16 tries")
	return 0
}

// skipIfNoVsockTransport is the cross-platform skip probe used by the shared
// rename-stress harness (vsock_stress_test.go). The socket-stack probe
// alone is not enough: some hosts (CI VMs without a hypervisor) create
// AF_VSOCK sockets and even bind CID_ANY, but cannot complete a
// loopback dial to CID_LOCAL. Probe a real dial and skip when the
// transport cannot carry one.
func skipIfNoVsockTransport(t *testing.T) {
	t.Helper()
	skipIfNoVsock(t)
	probeVsockLoopback(t)
}

// probeVsockLoopback skips unless a dial to a locally bound
// CID_ANY listener completes. The listener is never accepted from:
// a completed dial (kernel handshake into the backlog) is enough
// to prove loopback transport, and a failed or hung dial means
// this environment cannot run vsock loopback tests.
func probeVsockLoopback(t *testing.T) {
	t.Helper()
	port := freeVsockPort(t)
	l, err := vsockListen(port)
	if err != nil {
		t.Skipf("vsock loopback listen unavailable on this host: %v", err)
	}
	defer func() { _ = l.Close() }()
	dialDone := make(chan error, 1)
	go func() {
		conn, dialErr := vsockDial(port)
		if conn != nil {
			_ = conn.Close()
		}
		dialDone <- dialErr
	}()
	select {
	case dialErr := <-dialDone:
		if dialErr != nil {
			t.Skipf("no vsock loopback transport on this host: %v", dialErr)
		}
	case <-time.After(5 * time.Second):
		t.Skipf("vsock loopback dial timed out on this host")
	}
}

// TestVsockRenameStressCount is the L8 regression lock: concurrent
// create/write/rename-replace/readback cycles over AF_VSOCK loopback with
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

// TestVsockBindFreeAndOccupied is S3: a free port binds, and rebinding the
// occupied one fails with EADDRINUSE.
func TestVsockBindFreeAndOccupied(t *testing.T) {
	skipIfNoVsock(t)
	port := freeVsockPort(t)

	l1, err := vsockListen(port)
	if err != nil {
		t.Fatalf("bind free port %d: %v", port, err)
	}
	defer func() { _ = l1.Close() }()
	if l1.Addr() == nil {
		t.Fatal("listener Addr is nil")
	}

	l2, err := vsockListen(port)
	if err == nil {
		_ = l2.Close()
		t.Fatalf("rebind occupied port %d: expected EADDRINUSE, got nil", port)
	}
	if !errors.Is(err, unix.EADDRINUSE) {
		t.Fatalf("rebind occupied port: err = %v, want EADDRINUSE", err)
	}
}

// TestVsockEndToEnd is S4: wildcard (CID_ANY) listen + local dial, then
// Tversion (via NewClient) plus a rename over AF_VSOCK. It skips when the
// host has no vsock loopback transport.
func TestVsockEndToEnd(t *testing.T) {
	skipIfNoVsockTransport(t)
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
		if isVsockUnsupported(err) {
			t.Skipf("no vsock loopback transport on this host: %v", err)
		}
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

	got, err := os.ReadFile(filepath.Join(dir, newName))
	if err != nil {
		t.Fatalf("ReadFile after rename: %v", err)
	}
	if string(got) != content {
		t.Fatalf("renamed content = %q, want %q", got, content)
	}
	if _, err := os.Stat(filepath.Join(dir, oldName)); !os.IsNotExist(err) {
		t.Fatalf("old name still present: %v", err)
	}
}
