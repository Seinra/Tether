// Copyright 2026 The Tether Authors.
//
// T1: pure table matrix + guards (table-first POSIX coherence).

package p9_test

import (
	"testing"

	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/p9"
)

func newTestTable() (*p9.LockTable, uint64) {
	return p9.NewLockTable(64), 0xA11CE
}

func mustGrant(t *testing.T, tb *p9.LockTable, fileID uint64, client string, pid int, typ p9.LockType, start, length uint64) {
	t.Helper()
	st, err := tb.TryLockTest(fileID, client, pid, typ, start, length)
	if err != nil || st != p9.LockStatusOK {
		t.Fatalf("TryLock(%q,%d,%v,%d,%d) = (%v,%v), want (OK,nil)", client, pid, typ, start, length, st, err)
	}
}

func mustBlock(t *testing.T, tb *p9.LockTable, fileID uint64, client string, pid int, typ p9.LockType, start, length uint64) {
	t.Helper()
	st, err := tb.TryLockTest(fileID, client, pid, typ, start, length)
	if err != nil || st != p9.LockStatusBlocked {
		t.Fatalf("TryLock(%q,%d,%v,%d,%d) = (%v,%v), want (Blocked,nil)", client, pid, typ, start, length, st, err)
	}
}

func TestLockTablePOSIXMatrix(t *testing.T) {
	tests := []struct {
		name    string
		first   p9.LockType
		second  p9.LockType
		overlap bool // second range overlaps first
		want    p9.LockStatus
	}{
		{"read-shares-read-overlap", p9.ReadLock, p9.ReadLock, true, p9.LockStatusOK},
		{"read-shares-read-disjoint", p9.ReadLock, p9.ReadLock, false, p9.LockStatusOK},
		{"read-vs-write-overlap-denied", p9.ReadLock, p9.WriteLock, true, p9.LockStatusBlocked},
		{"write-vs-read-overlap-denied", p9.WriteLock, p9.ReadLock, true, p9.LockStatusBlocked},
		{"write-vs-write-overlap-denied", p9.WriteLock, p9.WriteLock, true, p9.LockStatusBlocked},
		{"write-vs-write-disjoint-ok", p9.WriteLock, p9.WriteLock, false, p9.LockStatusOK},
		{"read-vs-write-disjoint-ok", p9.ReadLock, p9.WriteLock, false, p9.LockStatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tb, fid := newTestTable()
			mustGrant(t, tb, fid, "holder", 1, tt.first, 10, 20)
			var s, l uint64 = 15, 10
			if !tt.overlap {
				s, l = 1000, 10
			}
			st, err := tb.TryLockTest(fid, "other", 2, tt.second, s, l)
			if err != nil || st != tt.want {
				t.Fatalf("second lock = (%v,%v), want (%v,nil)", st, err, tt.want)
			}
		})
	}
}

func TestLockTableSameClientIdempotent(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "c", 1, p9.WriteLock, 10, 20)
	before := tb.Count()
	mustGrant(t, tb, fid, "c", 1, p9.WriteLock, 10, 20)
	if got := tb.Count(); got != before {
		t.Fatalf("idempotent re-lock changed count: was %d, now %d", before, got)
	}
	// Write covers Read: requesting Read over held Write is OK without growth.
	mustGrant(t, tb, fid, "c", 1, p9.ReadLock, 12, 5)
	if got := tb.Count(); got != before {
		t.Fatalf("covered Read changed count: was %d, now %d", before, got)
	}
	// Different pid, same client string => different owner => denied.
	mustBlock(t, tb, fid, "c", 2, p9.WriteLock, 10, 20)
}

func TestLockTableInfiniteLength(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "holder", 1, p9.WriteLock, 100, 0) // to EOF
	mustBlock(t, tb, fid, "other", 2, p9.ReadLock, 1<<60, 100)
	// Disjoint finite range before the infinite start is fine.
	mustGrant(t, tb, fid, "other", 2, p9.ReadLock, 0, 100)
}

func TestLockTableUnlockSplitsAndRejects(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "c", 1, p9.WriteLock, 10, 20) // [10,30)
	before := tb.Count()
	// Unlock of a non-held lock is rejected and leaves state unchanged.
	if _, err := tb.TryLockTest(fid, "nobody", 9, p9.Unlock, 10, 20); err == nil {
		t.Fatalf("Unlock non-held: got nil error, want EINVAL-class rejection")
	} else if !isEinval(err) {
		t.Fatalf("Unlock non-held: got %v, want EINVAL", err)
	}
	if got := tb.Count(); got != before {
		t.Fatalf("rejected Unlock mutated state: was %d, now %d", before, got)
	}
	// Partial unlock splits: [10,30) minus [15,20) => [10,15) + [20,30).
	if _, err := tb.TryLockTest(fid, "c", 1, p9.Unlock, 15, 5); err != nil {
		t.Fatalf("partial Unlock: %v", err)
	}
	// Middle is free, edges still held.
	mustGrant(t, tb, fid, "other", 2, p9.WriteLock, 15, 5)
	mustBlock(t, tb, fid, "other", 2, p9.WriteLock, 10, 5)
	mustBlock(t, tb, fid, "other", 2, p9.WriteLock, 20, 10)
}

func TestLockTableInvalidTypeRejectedUnchanged(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "c", 1, p9.ReadLock, 0, 10)
	before := tb.Count()
	if _, err := tb.TryLockTest(fid, "c", 1, p9.LockType(99), 0, 10); err == nil {
		t.Fatalf("invalid type: got nil error")
	}
	if got := tb.Count(); got != before {
		t.Fatalf("invalid type mutated state: was %d, now %d", before, got)
	}
}

func TestLockTableExhaustionBound(t *testing.T) {
	tb := p9.NewLockTable(4)
	fid := uint64(0xB0FF)
	for i := 0; i < 4; i++ {
		mustGrant(t, tb, fid, "c", 100+i, p9.WriteLock, uint64(i*100), 10)
	}
	before := tb.Count()
	st, err := tb.TryLockTest(fid, "late", 999, p9.WriteLock, 9999, 10)
	if err == nil || st != p9.LockStatusError {
		t.Fatalf("exhausted grant = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	if !isEnolck(err) {
		t.Fatalf("exhausted grant err = %v, want ENOLCK", err)
	}
	if got := tb.Count(); got != before {
		t.Fatalf("exhausted grant mutated state: was %d, now %d", before, got)
	}
}

func TestLockTableGetLockContract(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "holder", 42, p9.WriteLock, 10, 20)
	typ, start, length, pid, client, err := tb.GetLockTest(fid, "asker", 7, p9.ReadLock, 15, 5)
	if err != nil {
		t.Fatalf("GetLock: %v", err)
	}
	if typ != p9.WriteLock || start != 10 || length != 20 || pid != 42 || client != "holder" {
		t.Fatalf("GetLock = (%v,%d,%d,%d,%q), want (WriteLock,10,20,42,holder)", typ, start, length, pid, client)
	}
	// No conflict => Unlock echo with request identity.
	typ, start, length, pid, _, err = tb.GetLockTest(fid, "asker", 7, p9.ReadLock, 1000, 5)
	if err != nil || typ != p9.Unlock || start != 1000 || length != 5 || pid != 7 {
		t.Fatalf("GetLock no-conflict = (%v,%d,%d,%d,%v), want (Unlock,1000,5,7,nil)", typ, start, length, pid, err)
	}
	// Own locks never conflict with self.
	typ, _, _, _, _, err = tb.GetLockTest(fid, "holder", 42, p9.ReadLock, 15, 5)
	if err != nil || typ != p9.Unlock {
		t.Fatalf("GetLock self = (%v,%v), want (Unlock,nil)", typ, err)
	}
}

func isEinval(err error) bool {
	return err == linux.EINVAL
}

func isEnolck(err error) bool {
	return err == linux.ENOLCK
}
