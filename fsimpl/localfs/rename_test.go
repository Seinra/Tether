package localfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Seinra/Tether/tether"
)

// Composer scenario 1: rename over an existing file must replace it.
// Goes through the 9P surface (Attach/Walk/RenameAt), not internal storage.
func TestRenameOverExisting(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	if err := root.RenameAt("a", root, "b"); err != nil {
		t.Fatalf("RenameAt(a -> b, over existing) = %v, want nil", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old" {
		t.Errorf("target content = %q, want %q", got, "old")
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
		t.Errorf("source still exists after rename-over-existing")
	}
}

// Composer scenario 2: rename while the source is open by another handle.
// The open handle (via 9P Open) must not block the rename.
func TestRenameWhileSourceOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "src"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	_, src, err := root.Walk([]string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, _, err := src.Open(tether.ReadOnly); err != nil {
		t.Fatal(err)
	}

	// Rename while src is still open.
	if err := root.RenameAt("src", root, "dst"); err != nil {
		t.Fatalf("RenameAt(src -> dst) with src open = %v, want nil", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "dst")); err != nil {
		t.Errorf("renamed target missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "src")); !os.IsNotExist(err) {
		t.Errorf("source still exists after rename-while-open")
	}
}

// Composer scenario 3: temp-file-replace end-to-end through 9P.
// Create tmp via 9P, write new content, rename over target while the
// tmp handle is still open (editor-style), then verify target content.
func TestTempFileReplaceVia9P(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target"), []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	tmp, _, _, err := root.Create("tmp", tether.ReadWrite, 0644, tether.NoUID, tether.NoGID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteAt([]byte("v2"), 0); err != nil {
		tmp.Close()
		t.Fatalf("WriteAt(tmp) = %v", err)
	}

	// Rename over target while tmp is still open.
	if err := root.RenameAt("tmp", root, "target"); err != nil {
		tmp.Close()
		t.Fatalf("RenameAt(tmp -> target) with tmp open = %v, want nil", err)
	}
	// The renamed-out handle still closes cleanly.
	if err := tmp.Close(); err != nil {
		t.Fatalf("Close(renamed tmp) = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "target"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "v2" {
		t.Errorf("target content = %q, want %q", got, "v2")
	}
}

// Negative pin: a failed rename must leave stored state unchanged.
func TestRenameMissingSourceLeavesStateUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	if err := root.RenameAt("missing", root, "keep"); err == nil {
		t.Fatal("RenameAt(missing -> keep) = nil, want error")
	}
	got, err := os.ReadFile(filepath.Join(dir, "keep"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep" {
		t.Errorf("target content after failed rename = %q, want %q", got, "keep")
	}
}
