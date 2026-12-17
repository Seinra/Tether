package localfs

import (
	"os"
	"path/filepath"
	"testing"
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
