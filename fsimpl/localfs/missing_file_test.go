package localfs

import (
	"errors"
	"os"
	"testing"

	"github.com/Seinra/Tether/linux"
)

// TestWalkMissingFileIsENOENT pins ENOENT-on-wire for a missing path:
// a guest opening an absent file must see ENOENT (2), never EIO
// (linux.ExtractErrno falls back to EIO only for unclassified errors,
// and os.ErrNotExist matches first). Regression guard for the
// 2026-12-17 Conduit suspicion (guest saw EIO on absent storage.conf).
func TestWalkMissingFileIsENOENT(t *testing.T) {
	attacher := Attacher(t.TempDir())
	file, err := attacher.Attach()
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	for _, names := range [][]string{
		{"does-not-exist.txt"},
		{"no-dir", "does-not-exist.txt"},
	} {
		_, _, err := file.Walk(names)
		if err == nil {
			t.Fatalf("Walk(%v): err = nil, want ENOENT failure", names)
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Walk(%v): err = %v, want errors.Is os.ErrNotExist", names, err)
		}
		if got := linux.ExtractErrno(err); got != linux.ENOENT {
			t.Errorf("Walk(%v): ExtractErrno = %v (%d), want ENOENT (%d)", names, got, uint(got), uint(linux.ENOENT))
		}
	}
}
