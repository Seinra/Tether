// Copyright 2026 The Tether Authors.
//
// T1: pure table matrix + guards (table-first POSIX coherence).

package tether_test

import (
	"testing"

	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

func newTestTable() (*tether.LockTable, uint64) {
	return tether.NewLockTable(64), 0xA11CE
}

func mustGrant(t *testing.T, tb *tether.LockTable, fileID uint64, client string, pid int, typ tether.LockType, start, length uint64) {
	t.Helper()
	st, err := tb.TryLockTest(fileID, client, pid, typ, start, length)
	if err != nil || st != tether.LockStatusOK {
		t.Fatalf("TryLock(%q,%d,%v,%d,%d) = (%v,%v), want (OK,nil)", client, pid, typ, start, length, st, err)
	}
}

func mustBlock(t *testing.T, tb *tether.LockTable, fileID uint64, client string, pid int, typ tether.LockType, start, length uint64) {
	t.Helper()
	st, err := tb.TryLockTest(fileID, client, pid, typ, start, length)
	if err != nil || st != tether.LockStatusBlocked {
		t.Fatalf("TryLock(%q,%d,%v,%d,%d) = (%v,%v), want (Blocked,nil)", client, pid, typ, start, length, st, err)
	}
}

func TestLockTablePOSIXMatrix(t *testing.T) {
	tests := []struct {
		name    string
		first   tether.LockType
		second  tether.LockType
		overlap bool // second range overlaps first
		want    tether.LockStatus
	}{
		{"read-shares-read-overlap", tether.ReadLock, tether.ReadLock, true, tether.LockStatusOK},
		{"read-shares-read-disjoint", tether.ReadLock, tether.ReadLock, false, tether.LockStatusOK},
		{"read-vs-write-overlap-denied", tether.ReadLock, tether.WriteLock, true, tether.LockStatusBlocked},
		{"write-vs-read-overlap-denied", tether.WriteLock, tether.ReadLock, true, tether.LockStatusBlocked},
		{"write-vs-write-overlap-denied", tether.WriteLock, tether.WriteLock, true, tether.LockStatusBlocked},
		{"write-vs-write-disjoint-ok", tether.WriteLock, tether.WriteLock, false, tether.LockStatusOK},
		{"read-vs-write-disjoint-ok", tether.ReadLock, tether.WriteLock, false, tether.LockStatusOK},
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
	mustGrant(t, tb, fid, "c", 1, tether.WriteLock, 10, 20)
	before := tb.Count()
	mustGrant(t, tb, fid, "c", 1, tether.WriteLock, 10, 20)
	if got := tb.Count(); got != before {
		t.Fatalf("idempotent re-lock changed count: was %d, now %d", before, got)
	}
	// Write covers Read: requesting Read over held Write is OK without growth.
	mustGrant(t, tb, fid, "c", 1, tether.ReadLock, 12, 5)
	if got := tb.Count(); got != before {
		t.Fatalf("covered Read changed count: was %d, now %d", before, got)
	}
	// Different pid, same client string => different owner => denied.
	mustBlock(t, tb, fid, "c", 2, tether.WriteLock, 10, 20)
}

func TestLockTableInfiniteLength(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "holder", 1, tether.WriteLock, 100, 0) // to EOF
	mustBlock(t, tb, fid, "other", 2, tether.ReadLock, 1<<60, 100)
	// Disjoint finite range before the infinite start is fine.
	mustGrant(t, tb, fid, "other", 2, tether.ReadLock, 0, 100)
}

func TestLockTableUnlockSplitsAndRejects(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "c", 1, tether.WriteLock, 10, 20) // [10,30)
	before := tb.Count()
	// Unlock of a non-held lock is rejected and leaves state unchanged.
	if _, err := tb.TryLockTest(fid, "nobody", 9, tether.Unlock, 10, 20); err == nil {
		t.Fatalf("Unlock non-held: got nil error, want EINVAL-class rejection")
	} else if !isEinval(err) {
		t.Fatalf("Unlock non-held: got %v, want EINVAL", err)
	}
	if got := tb.Count(); got != before {
		t.Fatalf("rejected Unlock mutated state: was %d, now %d", before, got)
	}
	// Partial unlock splits: [10,30) minus [15,20) => [10,15) + [20,30).
	if _, err := tb.TryLockTest(fid, "c", 1, tether.Unlock, 15, 5); err != nil {
		t.Fatalf("partial Unlock: %v", err)
	}
	// Middle is free, edges still held.
	mustGrant(t, tb, fid, "other", 2, tether.WriteLock, 15, 5)
	mustBlock(t, tb, fid, "other", 2, tether.WriteLock, 10, 5)
	mustBlock(t, tb, fid, "other", 2, tether.WriteLock, 20, 10)
}

func TestLockTableInvalidTypeRejectedUnchanged(t *testing.T) {
	tb, fid := newTestTable()
	mustGrant(t, tb, fid, "c", 1, tether.ReadLock, 0, 10)
	before := tb.Count()
	if _, err := tb.TryLockTest(fid, "c", 1, tether.LockType(99), 0, 10); err == nil {
		t.Fatalf("invalid type: got nil error")
	}
	if got := tb.Count(); got != before {
		t.Fatalf("invalid type mutated state: was %d, now %d", before, got)
	}
}

func TestLockTableExhaustionBound(t *testing.T) {
	tb := tether.NewLockTable(4)
	fid := uint64(0xB0FF)
	for i := 0; i < 4; i++ {
		mustGrant(t, tb, fid, "c", 100+i, tether.WriteLock, uint64(i*100), 10)
	}
	before := tb.Count()
	st, err := tb.TryLockTest(fid, "late", 999, tether.WriteLock, 9999, 10)
	if err == nil || st != tether.LockStatusError {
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
	mustGrant(t, tb, fid, "holder", 42, tether.WriteLock, 10, 20)
	typ, start, length, pid, client, err := tb.GetLockTest(fid, "asker", 7, tether.ReadLock, 15, 5)
	if err != nil {
		t.Fatalf("GetLock: %v", err)
	}
	if typ != tether.WriteLock || start != 10 || length != 20 || pid != 42 || client != "holder" {
		t.Fatalf("GetLock = (%v,%d,%d,%d,%q), want (WriteLock,10,20,42,holder)", typ, start, length, pid, client)
	}
	// No conflict => Unlock echo with request identity.
	typ, start, length, pid, _, err = tb.GetLockTest(fid, "asker", 7, tether.ReadLock, 1000, 5)
	if err != nil || typ != tether.Unlock || start != 1000 || length != 5 || pid != 7 {
		t.Fatalf("GetLock no-conflict = (%v,%d,%d,%d,%v), want (Unlock,1000,5,7,nil)", typ, start, length, pid, err)
	}
	// Own locks never conflict with self.
	typ, _, _, _, _, err = tb.GetLockTest(fid, "holder", 42, tether.ReadLock, 15, 5)
	if err != nil || typ != tether.Unlock {
		t.Fatalf("GetLock self = (%v,%v), want (Unlock,nil)", typ, err)
	}
}

// LT-R3-unlock-cap-enolck (a): at the cap, a partial Unlock that splits
// the holder's entry succeeds instead of failing ENOLCK with the lock
// retained. Remaining fragments still exclude rivals; the freed range is
// grantable only once the global count drops back under the cap (new
// grants are never exempt — see (b)).
func TestLockTableUnlockSplitExemptAtCap(t *testing.T) {
	tb := tether.NewLockTable(4)
	fid := uint64(0xCA9)
	mustGrant(t, tb, fid, "holder", 1, tether.WriteLock, 0, 100)
	mustGrant(t, tb, fid, "filler-a", 100, tether.WriteLock, 1000, 10)
	mustGrant(t, tb, fid, "filler-b", 101, tether.WriteLock, 2000, 10)
	mustGrant(t, tb, fid, "filler-c", 102, tether.WriteLock, 3000, 10)
	if got := tb.Count(); got != 4 {
		t.Fatalf("setup count = %d, want 4 (at cap)", got)
	}
	// Partial unlock splits [0,100) around [40,50): exempt over the cap.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 40, 10); err != nil {
		t.Fatalf("at-cap partial Unlock = %v, want nil (LT-R3-unlock-cap-enolck)", err)
	}
	if got := tb.Count(); got != 5 {
		t.Fatalf("count after exempt split = %d, want 5 (cap 4 + 1 split fragment)", got)
	}
	// Rival still blocked on both remaining fragments.
	mustBlock(t, tb, fid, "rival", 2, tether.WriteLock, 10, 10)
	mustBlock(t, tb, fid, "rival", 2, tether.WriteLock, 60, 10)
	// Freed range: a new grant is never exempt, so at count 5 > cap 4 it
	// still fails ENOLCK and leaves state unchanged.
	st, err := tb.TryLockTest(fid, "rival", 2, tether.WriteLock, 40, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("freed-range grant over cap = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	if got := tb.Count(); got != 5 {
		t.Fatalf("rejected freed-range grant mutated state: count = %d, want 5", got)
	}
	// Holder releases both fragments; the freed range becomes grantable.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 0, 40); err != nil {
		t.Fatalf("release left fragment: %v", err)
	}
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 50, 50); err != nil {
		t.Fatalf("release right fragment: %v", err)
	}
	mustGrant(t, tb, fid, "rival", 2, tether.WriteLock, 40, 10)
	if got := tb.Count(); got != 4 {
		t.Fatalf("count after release + freed grant = %d, want 4", got)
	}
}

// LT-R3-unlock-cap-enolck (b): the exemption covers Unlock splits only.
// A brand-new grant at (or over) the cap still fails ENOLCK with state
// unchanged, before and after an exempt split.
func TestLockTableNewGrantAtCapStillEnolckAfterUnlockSplit(t *testing.T) {
	tb := tether.NewLockTable(2)
	fid := uint64(0xCA9B)
	mustGrant(t, tb, fid, "holder", 1, tether.WriteLock, 0, 100)
	mustGrant(t, tb, fid, "filler", 100, tether.WriteLock, 1000, 10)
	st, err := tb.TryLockTest(fid, "late", 999, tether.WriteLock, 9000, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("grant at cap = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	if got := tb.Count(); got != 2 {
		t.Fatalf("rejected grant mutated state: count = %d, want 2", got)
	}
	// Exempt split pushes the table to 3; grants stay capped.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 40, 10); err != nil {
		t.Fatalf("exempt split: %v", err)
	}
	st, err = tb.TryLockTest(fid, "late", 999, tether.WriteLock, 9000, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("grant over cap after split = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	if got := tb.Count(); got != 3 {
		t.Fatalf("rejected grant after split mutated state: count = %d, want 3", got)
	}
}

// LT-R3-unlock-cap-enolck (c): the exemption is bounded. The holder held
// exactly 1 entry when the table filled, so split/relock cycling may
// exceed the cap by at most that 1 (ceiling = cap+1): fragments born of
// an exempt split cannot split again over the cap, and relocking the
// freed range is a new grant (never exempt). Edge truncations and full
// releases of fragments always proceed (delta <= 0).
func TestLockTableUnlockSplitExemptionBounded(t *testing.T) {
	const tableCap = 4
	const exemptionCeiling = tableCap + 1 // holder pre-existing entries at cap = 1
	tb := tether.NewLockTable(tableCap)
	fid := uint64(0xCA9C)
	mustGrant(t, tb, fid, "holder", 1, tether.WriteLock, 0, 100)
	mustGrant(t, tb, fid, "filler-a", 100, tether.WriteLock, 1000, 10)
	mustGrant(t, tb, fid, "filler-b", 101, tether.WriteLock, 2000, 10)
	mustGrant(t, tb, fid, "filler-c", 102, tether.WriteLock, 3000, 10)
	assertWithinCeiling := func(step string) {
		t.Helper()
		if got := tb.Count(); got > exemptionCeiling {
			t.Fatalf("%s: count = %d exceeds exemption ceiling %d", step, got, exemptionCeiling)
		}
	}
	// First interior split: exempt, lands exactly on the ceiling.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 40, 10); err != nil {
		t.Fatalf("first split: %v", err)
	}
	assertWithinCeiling("first split")
	// Splitting a split-born fragment over the cap: ENOLCK, unchanged.
	st, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 10, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("split of split-born fragment = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	mustBlock(t, tb, fid, "rival", 2, tether.WriteLock, 10, 10)
	assertWithinCeiling("split-born resplit rejected")
	// Relocking the freed range is a new grant: never exempt.
	st, err = tb.TryLockTest(fid, "holder", 1, tether.WriteLock, 40, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("relock freed range over cap = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	assertWithinCeiling("relock rejected")
	// Edge truncation of a fragment (delta 0) still proceeds over the cap.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 0, 10); err != nil {
		t.Fatalf("edge truncation over cap: %v", err)
	}
	if got := tb.Count(); got != exemptionCeiling {
		t.Fatalf("count after truncation = %d, want %d", got, exemptionCeiling)
	}
	mustBlock(t, tb, fid, "rival", 2, tether.WriteLock, 10, 10)
	// Interior split of the other fragment over the cap: rejected again.
	st, err = tb.TryLockTest(fid, "holder", 1, tether.Unlock, 60, 10)
	if err == nil || st != tether.LockStatusError || !isEnolck(err) {
		t.Fatalf("second fragment split = (%v,%v), want (Error,ENOLCK)", st, err)
	}
	assertWithinCeiling("second fragment split rejected")
	// Full release drops under the cap; a fresh grant + split may use the
	// same one-fragment headroom again, never more.
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 10, 90); err != nil {
		t.Fatalf("full release: %v", err)
	}
	mustGrant(t, tb, fid, "holder", 1, tether.WriteLock, 0, 100)
	if _, err := tb.TryLockTest(fid, "holder", 1, tether.Unlock, 40, 10); err != nil {
		t.Fatalf("second cycle split: %v", err)
	}
	if got := tb.Count(); got != exemptionCeiling {
		t.Fatalf("second cycle count = %d, want ceiling %d", got, exemptionCeiling)
	}
	assertWithinCeiling("second cycle")
}

func isEinval(err error) bool {
	return err == linux.EINVAL
}

func isEnolck(err error) bool {
	return err == linux.ENOLCK
}

// TestLockTableUnlockDeltaNonPositiveMultiOwner is the independent
// verifier's durable probe for the T9 blocker: after X's exempt
// splits push the table over cap, Y's delta<=0 unlocks (edge
// truncation, then full release of its last fragment) must proceed
// — releasing must not depend on another owner's exempt splits.
func TestLockTableUnlockDeltaNonPositiveMultiOwner(t *testing.T) {
	tb := tether.NewLockTable(4)
	fid := uint64(0xCAFE1)
	mustGrant(t, tb, fid, "x-owner", 1, tether.WriteLock, 0, 100)
	mustGrant(t, tb, fid, "x-owner", 1, tether.WriteLock, 1000, 10)
	mustGrant(t, tb, fid, "x-owner", 1, tether.WriteLock, 2000, 10)
	mustGrant(t, tb, fid, "y-owner", 2, tether.WriteLock, 3000, 10)
	for _, u := range [][2]uint64{{40, 10}, {1005, 2}, {2005, 2}} {
		if _, err := tb.TryLockTest(fid, "x-owner", 1, tether.Unlock, u[0], u[1]); err != nil {
			t.Fatalf("x exempt split [%d,+%d): %v", u[0], u[1], err)
		}
	}
	if got := tb.Count(); got != 7 {
		t.Fatalf("count=%d want 7", got)
	}
	if _, err := tb.TryLockTest(fid, "y-owner", 2, tether.Unlock, 3000, 5); err != nil {
		t.Fatalf("y edge truncation (delta 0) over cap: %v", err)
	}
	if _, err := tb.TryLockTest(fid, "y-owner", 2, tether.Unlock, 3005, 5); err != nil {
		t.Fatalf("y full release (delta -1) over cap: %v", err)
	}
	if got := tb.Count(); got != 6 {
		t.Fatalf("count=%d want 6", got)
	}
}
