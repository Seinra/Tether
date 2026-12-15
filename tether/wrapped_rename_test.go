// Copyright 2026 The Tether Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package tether_test

// Rename (and Link) through a 9P server must survive lock-tracked fids:
// every walked fid is wrapped server-side (handlers.go: wrapForLocks), so
// the old direct newDir.(*Local) assertion panicked on ANY server rename,
// surfacing as Rlerror EFAULT (Conduit Hyper-V repro: a single os.replace
// deterministically failed). Regression pin: rename + link via wrapped fids.

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/tether"
)

func serveLocalWire(t *testing.T, dir string) (tether.File, func()) {
	t.Helper()
	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = tether.NewServer(localfs.Attacher(dir)).Handle(srv, srv)
		close(done)
	}()
	client, err := tether.NewClient(cli)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	root, err := client.Attach("/")
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	return root, func() {
		_ = cli.Close()
		<-done
	}
}

func TestRenameViaWrappedFid(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "a"), []byte("hello"), 0666); err != nil {
		t.Fatal(err)
	}
	root, stop := serveLocalWire(t, tempDir)
	defer stop()

	if _, _, err := root.Walk([]string{"a"}); err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if err := root.RenameAt("a", root, "b"); err != nil {
		t.Fatalf("RenameAt via wrapped fid: %v (pre-fix: Rlerror EFAULT panic)", err)
	}
	if _, _, err := root.Walk([]string{"b"}); err != nil {
		t.Fatalf("Walk renamed: %v", err)
	}
	if _, _, err := root.Walk([]string{"a"}); err == nil {
		t.Fatal("old name still walks after rename")
	}
}

func TestLinkViaWrappedFid(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "a"), []byte("hello"), 0666); err != nil {
		t.Fatal(err)
	}
	root, stop := serveLocalWire(t, tempDir)
	defer stop()

	_, file, err := root.Walk([]string{"a"})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if err := root.Link(file, "c"); err != nil {
		t.Fatalf("Link via wrapped fid: %v (pre-fix: Rlerror EFAULT panic)", err)
	}
	if _, _, err := root.Walk([]string{"c"}); err != nil {
		t.Fatalf("Walk linked: %v", err)
	}
}
