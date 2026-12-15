// Copyright 2026 The Tether Authors.
//
// T3: Local.GetLock via the server-side table (platform-independent logic;
// exercises the same TableGetLock path the Windows lane and Linux lane share).

package localfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Seinra/Tether/tether"
)

func openTempFile(t *testing.T, name string) *Local {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("lockdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := Attacher(dir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	_, f, err := root.Walk([]string{name})
	if err != nil {
		t.Fatal(err)
	}
	l, ok := f.(*Local)
	if !ok {
		t.Fatalf("Walk returned %T, want *Local", f)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// Windows and Linux share this path: GetLock answers from the table, and a
// rival owner sees the holder while the owner itself sees Unlock.
func TestLocalGetLockViaTable(t *testing.T) {
	l := openTempFile(t, "getlock")
	if _, _, err := l.Open(tether.ReadWrite); err != nil {
		t.Fatal(err)
	}
	if st, err := l.Lock(1001, tether.WriteLock, 0, 10, 20, "table-owner"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("Lock = (%v,%v), want (OK,nil)", st, err)
	}
	typ, start, length, pid, client, err := l.GetLock(2002, tether.ReadLock, 15, 5, "table-rival")
	if err != nil {
		t.Fatalf("GetLock rival: %v", err)
	}
	if typ != tether.WriteLock || start != 10 || length != 20 || pid != 1001 || client != "table-owner" {
		t.Fatalf("GetLock rival = (%v,%d,%d,%d,%q), want (WriteLock,10,20,1001,table-owner)", typ, start, length, pid, client)
	}
	// Owner itself sees no conflict (self-check echoes Unlock).
	if typ, _, _, _, _, err := l.GetLock(1001, tether.ReadLock, 15, 5, "table-owner"); err != nil || typ != tether.Unlock {
		t.Fatalf("GetLock self = (%v,%v), want (Unlock,nil)", typ, err)
	}
	if st, err := l.Lock(1001, tether.Unlock, 0, 10, 20, "table-owner"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("Unlock = (%v,%v), want (OK,nil)", st, err)
	}
}

// Unlock of a non-held lock at the table layer is rejected and leaves stored
// state unchanged; Local stays usable afterwards.
func TestLocalTableUnlockRejectedUnchanged(t *testing.T) {
	l := openTempFile(t, "unlock-reject")
	if _, _, err := l.Open(tether.ReadWrite); err != nil {
		t.Fatal(err)
	}
	fileID, err := localFileID(l)
	if err != nil {
		t.Fatal(err)
	}
	before := tether.GlobalLockTable.Count()
	if err := tether.TableUnlock(fileID, "ghost", 9999, 0, 10); err == nil {
		t.Fatalf("TableUnlock non-held: got nil, want rejection")
	}
	if got := tether.GlobalLockTable.Count(); got != before {
		t.Fatalf("rejected TableUnlock mutated table: was %d, now %d", before, got)
	}
	// File still locks fine afterwards.
	if st, err := l.Lock(1001, tether.WriteLock, 0, 0, 10, "after"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("Lock after rejected unlock = (%v,%v), want (OK,nil)", st, err)
	}
	if st, err := l.Lock(1001, tether.Unlock, 0, 0, 10, "after"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("Unlock after = (%v,%v), want (OK,nil)", st, err)
	}
}
