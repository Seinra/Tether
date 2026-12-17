package localfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

// TestOpenStoreIfExistsEmptyRoot pins EX-R3-002: the read path must
// not consult a sidecar scoped by an empty share root (which would
// resolve relative to the process cwd). The write path already
// refuses via errMissingShareRoot (persistExecBits); reads fail
// open to heuristic-or-default without touching storage.
func TestOpenStoreIfExistsEmptyRoot(t *testing.T) {
	shareRoot := t.TempDir()
	t.Cleanup(func() { _ = CloseModeStores() })

	filePath := filepath.Join(shareRoot, "probe.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	key, err := fileIdentityKey(filePath, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storeForShareRoot(shareRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.put(key, 0); err != nil {
		t.Fatal(err)
	}
	if err := CloseModeStores(); err != nil {
		t.Fatal(err)
	}

	// From inside the share root, an empty root would find
	// ./.tether/execmodes.db relative to cwd if unguarded.
	t.Chdir(shareRoot)
	got, err := openStoreIfExists("")
	if err != nil {
		t.Fatalf("openStoreIfExists(\"\"): err = %v, want nil (fail-open miss)", err)
	}
	if got != nil {
		t.Fatalf("openStoreIfExists(\"\") = non-nil store, want nil (empty share root must not consult cwd-relative storage)")
	}
}

// TestIsReservedStoreNameCaseFold pins EX-R3-003: on case-insensitive
// filesystems a differently-cased variant of the reserved sidecar
// dir name must still be denied over 9P. The fold is unconditional
// (all platforms): a user dir named like the reserved store in any
// case is pathological, and protection against colliding with the
// sidecar wins over serving it.
func TestIsReservedStoreNameCaseFold(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{".tether", true},
		{".TETHER", true},
		{".Tether", true},
		{".tEtHeR", true},
		{".tetherx", false},
		{"x.tether", false},
		{".teth", false},
		{"", false},
	} {
		if got := isReservedStoreName(tc.name); got != tc.want {
			t.Errorf("isReservedStoreName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestReservedNameDenialSurfaces pins EX-R3-003 at every 9P surface
// (verifier F3/F4): Walk/Create/Mkdir/Symlink/Link/RenameAt deny
// case variants of the reserved name, and Readdir hides variant
// entries present on the host. All denial surfaces route through
// isReservedStoreName; this test would fail if a surface bypassed it.
func TestReservedNameDenialSurfaces(t *testing.T) {
	shareDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shareDir, "visible.txt"), []byte("v"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(shareDir, ".TETHER"), 0o755); err != nil {
		t.Fatal(err)
	}
	attached, err := Attacher(shareDir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	root, ok := attached.(*Local)
	if !ok {
		t.Fatalf("Attach returned %T, want *Local", attached)
	}
	_, visible, err := root.Walk([]string{"visible.txt"})
	if err != nil {
		t.Fatalf("Walk(visible.txt): %v", err)
	}
	for _, variant := range []string{".TETHER", ".Tether"} {
		if _, _, walkErr := root.Walk([]string{variant}); walkErr == nil || linux.ExtractErrno(walkErr) != linux.ENOENT {
			t.Errorf("Walk(%q) err = %v, want ENOENT", variant, walkErr)
		}
		if _, _, _, createErr := root.Create(variant, tether.ReadOnly, 0o644, 0, 0); createErr == nil || linux.ExtractErrno(createErr) != linux.EPERM {
			t.Errorf("Create(%q) err = %v, want EPERM", variant, createErr)
		}
		if _, mkdirErr := root.Mkdir(variant, 0o755, 0, 0); mkdirErr == nil || linux.ExtractErrno(mkdirErr) != linux.EPERM {
			t.Errorf("Mkdir(%q) err = %v, want EPERM", variant, mkdirErr)
		}
		if _, symErr := root.Symlink("visible.txt", variant, 0, 0); symErr == nil || linux.ExtractErrno(symErr) != linux.EPERM {
			t.Errorf("Symlink(newname=%q) err = %v, want EPERM", variant, symErr)
		}
		if linkErr := root.Link(visible, variant); linkErr == nil || linux.ExtractErrno(linkErr) != linux.EPERM {
			t.Errorf("Link(newname=%q) err = %v, want EPERM", variant, linkErr)
		}
		if renErr := root.RenameAt("visible.txt", root, variant); renErr == nil || linux.ExtractErrno(renErr) != linux.EPERM {
			t.Errorf("RenameAt(newName=%q) err = %v, want EPERM", variant, renErr)
		}
		if renErr := root.RenameAt(variant, root, "renamed.txt"); renErr == nil || linux.ExtractErrno(renErr) != linux.EPERM {
			t.Errorf("RenameAt(oldName=%q) err = %v, want EPERM", variant, renErr)
		}
	}
	seenVisible := false
	var offset uint64
	for {
		entries, readErr := root.Readdir(offset, 16)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(entries) == 0 {
			break
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name, tetherDirName) {
				t.Errorf("Readdir leaked reserved entry %q", entry.Name)
			}
			if entry.Name == "visible.txt" {
				seenVisible = true
			}
			offset = entry.Offset
		}
	}
	if !seenVisible {
		t.Fatal("Readdir never listed visible.txt (foundSeed guard)")
	}
}

// TestStripLongPathPrefixTable pins EX UNC coverage at the string
// level (verifier F2): both prefixed forms convert, everything
// else passes through untouched (plain UNC included).
func TestStripLongPathPrefixTable(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`\\?\C:\share`, `C:\share`},
		{`\\?\UNC\srv\share`, `\\srv\share`},
		{`\\srv\share`, `\\srv\share`},
		{`C:\share`, `C:\share`},
		{`relative`, `relative`},
		{`/unix/path`, `/unix/path`},
		{"", ""},
		{`\\?\C:\`, `C:\`},
	} {
		if got := stripLongPathPrefix(tc.in); got != tc.want {
			t.Errorf("stripLongPathPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
