package localfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Seinra/Tether/tether"
)

// TestLongPathPrefixShareRoot is the UNC/\\?\ probe (EX advisory,
// exec-sidecar V4): a share root carrying the Win32 long-path prefix
// must survive Attach/Walk and the sidecar store roundtrip. Plain
// UNC (\\server\share) cannot be exercised hermetically here (needs
// a real SMB share); this pins the \\?\ form that TempDir can serve.
func TestLongPathPrefixShareRoot(t *testing.T) {
	t.Cleanup(func() { _ = CloseModeStores() })

	shareRoot := t.TempDir()
	longRoot := `\\?\` + shareRoot
	filePath := longRoot + `\probe.txt`
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write via long root %q: %v", longRoot, err)
	}

	attacher := Attacher(longRoot)
	rootFile, err := attacher.Attach()
	if err != nil {
		t.Fatalf("Attach(%q): %v", longRoot, err)
	}
	_, walked, err := rootFile.Walk([]string{"probe.txt"})
	if err != nil {
		t.Fatalf("Walk(probe.txt) via long root: %v", err)
	}
	if _, _, _, err := walked.GetAttr(tether.AttrMask{Mode: true}); err != nil {
		t.Fatalf("GetAttr via long root: %v", err)
	}

	// Sidecar roundtrip through the walked Local: its shareRoot/path
	// come from Attach, so this proves the prefixed root survives
	// the whole serving surface (identity, DB path, overlay read).
	walkedLocal, ok := walked.(*Local)
	if !ok {
		t.Fatalf("walked file type %T, want *Local", walked)
	}
	info, err := os.Stat(walkedLocal.path)
	if err != nil {
		t.Fatalf("stat walked path %q: %v", walkedLocal.path, err)
	}
	if err := persistExecBits(walkedLocal.shareRoot, walkedLocal.path, 0o755); err != nil {
		t.Fatalf("persistExecBits via long root: %v", err)
	}
	if got := overlayExecBits(0o644, walkedLocal.shareRoot, walkedLocal.path, info); got&execBitMask == 0 {
		t.Fatalf("overlayExecBits = %o, want exec bit from stored 0755", got)
	}
	if err := CloseModeStores(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(shareRoot, tetherDirName, execModesDBFileName)); err != nil {
		t.Fatalf("sidecar DB under plain share root: %v", err)
	}
}
