//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestResolveRootInaccessibleDir pins RH-R4-002 on unix: an existing
// directory without read/search permission must fail validation
// instead of passing startup and failing per-request later.
// Mode bits are unix semantics; Windows ACLs differ, hence !windows.
func TestResolveRootInaccessibleDir(t *testing.T) {
	if syscall.Geteuid() == 0 {
		t.Skip("euid 0 bypasses permission checks")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := resolveRoot(dir); err == nil {
		t.Fatalf("resolveRoot(%q): err = nil, want permission failure for 0o000 dir", dir)
	}
}
