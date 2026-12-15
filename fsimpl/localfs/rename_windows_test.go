//go:build windows

package localfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Seinra/Tether/tether"
)

// Windows share pin: a handle opened through 9P must carry
// FILE_SHARE_DELETE, so the OS allows rename/replace while it is open.
// This is the user-visible half of the per-site share audit (T1);
// the flag set itself is documented at each open site in code.
func TestOpenHandleShareDeletePin(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shared"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	_, f, err := root.Walk([]string{"shared"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := f.Open(tether.ReadOnly); err != nil {
		t.Fatal(err)
	}

	// With FILE_SHARE_DELETE on the 9P-opened handle, renaming the open
	// file must succeed instead of failing with Access Denied.
	if err := root.RenameAt("shared", root, "renamed"); err != nil {
		t.Fatalf("RenameAt(open file) = %v, want nil (FILE_SHARE_DELETE missing?)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "renamed")); err != nil {
		t.Fatalf("renamed target missing: %v", err)
	}
}
