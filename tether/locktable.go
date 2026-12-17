// Copyright 2026 The Tether Authors.
//
// Server-side POSIX advisory lock table (Phase 01 unit 1).
//
// Key choice (parent Design: stable across FIDs, document why hardlinks and
// renames stay coherent):
//
//   - Key = QID Path (uint64) obtained from File.GetAttr. For Local this is
//     the inode-derived qid path (dev+ino compressed, see localToQid):
//     stable across FIDs to the same file, coherent across hardlinks
//     (same dev+ino -> same path) and renames (inode unchanged).
//   - Rejected alternative: *pathNode pointer. It is stable across FIDs to
//     the same path and survives renames (node moves), but it splits
//     hardlinks by name (different paths -> different nodes -> different
//     keys), breaking POSIX per-inode coherence. QID Path is therefore
//     preferred.
//
// Owner = (client string, pid int). Same-owner re-lock of an overlapping
// range is idempotent OK (no duplicate entry when already covered; Write
// covers Read). POSIX matrix enforced on overlap: read-shares-read,
// write-excludes-all.
//
// Length 0 means "to EOF" (infinite), matching fcntl F_SETLK with l_len==0
// and the existing Linux lane (Flock_t.Len==0). Overflow saturates to
// infinite.
//
// Bound (exhaustion amendment): total entries capped at maxEntries; further
// grants fail with ENOLCK and leave stored state unchanged. Unlock splits
// are exempt within a bound (LT-R3-unlock-cap-enolck): an over-cap split
// proceeds only when it does not resplit a fragment born of a previous
// exempt split and stays within cap + the unlocking owner's pre-existing
// entries; otherwise ENOLCK with state unchanged. New grants are never
// exempt. Clunk/drop
// purge via lockTrackedFile.Close (covers tclunk and connection-drop stop()
// paths, both of which DecRef -> File.Close).

package tether

import (
	"context"
	"sync"

	"github.com/Seinra/Tether/linux"
)

// DefaultMaxLockTableEntries bounds the global advisory table against
// exhaustion by a malicious/buggy client. Total-cap (per amendment;
// per-connection accounting is follow-up).
const DefaultMaxLockTableEntries = 4096

// lockEntry is one granted lock.
type lockEntry struct {
	client   string
	pid      int
	lockType LockType
	start    uint64
	length   uint64 // 0 == infinite (to EOF)
	creator  *fidRef
	// shared is the unwrapped backend File the grant was made through
	// (nil for table-only callers); purge matches it so one Close
	// releases a whole clone-shared domain (F2).
	shared File
	// fromUnlockSplit marks a fragment born of an over-cap exempt Unlock
	// split (LT-R3-unlock-cap-enolck). The mark is the lineage bound: a
	// fragment carrying it cannot split again while over the cap, so
	// repeated interior unlocks cannot ratchet the table past the cap
	// by more than the pre-existing holdings of the splitting owners.
	fromUnlockSplit bool
}

// LockTable is a pure, backend-agnostic POSIX advisory lock table.
type LockTable struct {
	mu         sync.Mutex
	entries    map[uint64][]lockEntry
	total      int
	maxEntries int
	// wake is closed and replaced on every mutation that could unblock
	// a waiter (grant, unlock, purge). Waiters subscribe then re-check,
	// so no wakeup is missed either way (S2).
	wake chan struct{}
}

// NewLockTable returns an empty table capped at maxEntries.
func NewLockTable(maxEntries int) *LockTable {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxLockTableEntries
	}
	return &LockTable{
		entries:    make(map[uint64][]lockEntry),
		maxEntries: maxEntries,
		wake:       make(chan struct{}),
	}
}

// GlobalLockTable is the server-wide advisory table. Keyed by QID Path only
// (no per-Server split) so two Servers exporting the same underlying inode
// stay coherent; tests isolate by cleanup + unique QIDs.
var GlobalLockTable = NewLockTable(DefaultMaxLockTableEntries)

func lockEnd(start, length uint64) uint64 {
	if length == 0 {
		return ^uint64(0) // infinite (to EOF)
	}
	end := start + length
	if end < start {
		return ^uint64(0) // saturated overflow -> infinite
	}
	return end
}

func rangesOverlap(aStart, aLen, bStart, bLen uint64) bool {
	aEnd := lockEnd(aStart, aLen)
	bEnd := lockEnd(bStart, bLen)
	maxStart := aStart
	if bStart > maxStart {
		maxStart = bStart
	}
	minEnd := aEnd
	if bEnd < minEnd {
		minEnd = bEnd
	}
	return maxStart < minEnd
}

func rangeCovers(eStart, eLen, rStart, rLen uint64) bool {
	eEnd := lockEnd(eStart, eLen)
	rEnd := lockEnd(rStart, rLen)
	return eStart <= rStart && rEnd <= eEnd
}

func sameOwner(aClient string, aPid int, bClient string, bPid int) bool {
	return aPid == bPid && aClient == bClient
}

// conflicts reports whether an existing entry conflicts with a request.
func conflicts(existing lockEntry, reqClient string, reqPid int, reqType LockType, reqStart, reqLen uint64) bool {
	if reqType == Unlock || existing.lockType == Unlock {
		return false
	}
	if !rangesOverlap(existing.start, existing.length, reqStart, reqLen) {
		return false
	}
	if sameOwner(existing.client, existing.pid, reqClient, reqPid) {
		return false
	}
	// Read-shares-read; everything else with overlap conflicts.
	if existing.lockType == ReadLock && reqType == ReadLock {
		return false
	}
	return true
}

// Count returns the total granted entries (for tests).
func (t *LockTable) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

// tryLock grants or denies. Idempotent for same owner when already covered
// (returns added=false so callers roll back only what THIS call added, F1).
// Rejected input (bad type, ENOLCK cap) leaves stored state unchanged.
func (t *LockTable) tryLock(fileID uint64, client string, pid int, typ LockType, start, length uint64, creator *fidRef) (LockStatus, bool, error) {
	if typ != ReadLock && typ != WriteLock && typ != Unlock {
		return LockStatusError, false, linux.EINVAL
	}
	if typ == Unlock {
		if err := t.unlock(fileID, client, pid, start, length); err != nil {
			return LockStatusError, false, err
		}
		return LockStatusOK, false, nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	list := t.entries[fileID]
	// Conflict check against other owners.
	for _, entry := range list {
		if conflicts(entry, client, pid, typ, start, length) {
			return LockStatusBlocked, false, nil
		}
	}
	// Idempotent: already covered by own lock (Write covers Read).
	for _, entry := range list {
		if !sameOwner(entry.client, entry.pid, client, pid) {
			continue
		}
		if entry.lockType == WriteLock && (typ == ReadLock || typ == WriteLock) {
			if rangeCovers(entry.start, entry.length, start, length) {
				return LockStatusOK, false, nil
			}
		}
		if entry.lockType == typ && rangeCovers(entry.start, entry.length, start, length) {
			return LockStatusOK, false, nil
		}
	}
	// Attribute the grant to the shared underlying File so one Close
	// releases everything granted through it (clone purge, F2).
	var shared File
	if creator != nil {
		shared = underlyingFile(creator.file)
	}
	// Snapshot before mutating so ENOLCK leaves state unchanged.
	newList := make([]lockEntry, 0, len(list)+1)
	if typ == WriteLock {
		// Upgrade/replace: drop overlapping own entries, keep others.
		for _, entry := range list {
			if sameOwner(entry.client, entry.pid, client, pid) && rangesOverlap(entry.start, entry.length, start, length) {
				continue
			}
			newList = append(newList, entry)
		}
	} else {
		newList = append(newList, list...)
	}
	newList = append(newList, lockEntry{
		client:   client,
		pid:      pid,
		lockType: typ,
		start:    start,
		length:   length,
		creator:  creator,
		shared:   shared,
	})
	newTotal := t.total - len(list) + len(newList)
	if newTotal > t.maxEntries {
		return LockStatusError, false, linux.ENOLCK
	}
	t.entries[fileID] = newList
	t.total = newTotal
	t.broadcastLocked()
	return LockStatusOK, true, nil
}

// unlock removes overlapping own entries, splitting remainders. Errors with
// EINVAL (state unchanged) when nothing held for owner in range.
func (t *LockTable) unlock(fileID uint64, client string, pid int, start, length uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	list, ok := t.entries[fileID]
	if !ok {
		return linux.EINVAL
	}
	uEnd := lockEnd(start, length)
	// LT-R3-unlock-cap-enolck: per-owner accounting alongside the global
	// cap. Unlock identifies its owner by (client, pid) — the identity
	// this seam carries (the fid creator is not passed here, and the
	// nil-creator TableUnlock path must work) — so the exemption bound
	// counts that owner's pre-existing entries across the table.
	unlockingOwnerEntries := 0
	for _, ownerEntries := range t.entries {
		for _, ownerEntry := range ownerEntries {
			if sameOwner(ownerEntry.client, ownerEntry.pid, client, pid) {
				unlockingOwnerEntries++
			}
		}
	}
	var kept []lockEntry
	var splitRemainderIndexes []int
	splitBornResplit := false
	removed := 0
	for _, entry := range list {
		if !sameOwner(entry.client, entry.pid, client, pid) || !rangesOverlap(entry.start, entry.length, start, length) {
			kept = append(kept, entry)
			continue
		}
		removed++
		eEnd := lockEnd(entry.start, entry.length)
		remaindersBefore := len(kept)
		// Left remainder [entry.start, start).
		if entry.start < start {
			kept = append(kept, lockEntry{
				client:          entry.client,
				pid:             entry.pid,
				lockType:        entry.lockType,
				start:           entry.start,
				length:          start - entry.start,
				creator:         entry.creator,
				shared:          entry.shared,
				fromUnlockSplit: entry.fromUnlockSplit,
			})
		} else {
			// No left part.
		}
		// Right remainder [uEnd, eEnd).
		if uEnd < eEnd {
			var rLen uint64
			if entry.length == 0 || uEnd == ^uint64(0) {
				// Original infinite and unlock finite -> remainder
				// infinite from uEnd; unlock infinite -> no remainder.
				if length == 0 {
					// Unlock infinite: no right remainder.
				} else {
					rLen = 0 // infinite
				}
			} else {
				rLen = eEnd - uEnd
			}
			if length != 0 {
				kept = append(kept, lockEntry{
					client:          entry.client,
					pid:             entry.pid,
					lockType:        entry.lockType,
					start:           uEnd,
					length:          rLen,
					creator:         entry.creator,
					shared:          entry.shared,
					fromUnlockSplit: entry.fromUnlockSplit,
				})
			}
		}
		if len(kept)-remaindersBefore == 2 {
			// This entry split in two: candidate exempt fragments. They
			// are marked below only when the split actually lands over
			// the cap; under the cap they simply inherit the parent mark.
			splitRemainderIndexes = append(splitRemainderIndexes, remaindersBefore, remaindersBefore+1)
			if entry.fromUnlockSplit {
				splitBornResplit = true
			}
		}
	}
	if removed == 0 {
		return linux.EINVAL
	}
	// LT-R3-unlock-cap-enolck: releasing must not depend on unrelated
	// global fullness. A split that would exceed the cap is exempt only
	// within the bound — it replaces pre-existing holdings (1 entry ->
	// at most 2 per touched entry), never creates holdings from nothing,
	// and must not resplit a fragment an earlier exempt split produced.
	// The lineage condition is load-bearing: a purely dynamic bound
	// (cap + owner's current entries) ratchets, because each exempt
	// split raises the owner's count and with it the next ceiling.
	// Over-cap delta <= 0 (truncation/release) always proceeds —
	// unconditionally, before lineage/bound checks: another owner's
	// exempt splits must never trap this owner's release (independent-
	// verifier blocker on the first F3 candidate, multi-owner probe).
	// On rejection the stored state is unchanged. New grants in
	// tryLock stay capped with no exemption.
	delta := len(kept) - len(list)
	newTotal := t.total + delta
	if newTotal > t.maxEntries && delta > 0 {
		if splitBornResplit || newTotal > t.maxEntries+unlockingOwnerEntries {
			return linux.ENOLCK
		}
		for _, remainderIndex := range splitRemainderIndexes {
			kept[remainderIndex].fromUnlockSplit = true
		}
	}
	if len(kept) == 0 {
		delete(t.entries, fileID)
	} else {
		t.entries[fileID] = kept
	}
	t.total += len(kept) - len(list)
	t.broadcastLocked()
	return nil
}

// getLock returns the first conflicting entry or Unlock when none.
func (t *LockTable) getLock(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockType, uint64, uint64, int, string, error) {
	if typ != ReadLock && typ != WriteLock && typ != Unlock {
		return Unlock, 0, 0, 0, "", linux.EINVAL
	}
	if typ == Unlock {
		return Unlock, start, length, pid, client, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, entry := range t.entries[fileID] {
		if conflicts(entry, client, pid, typ, start, length) {
			return entry.lockType, entry.start, entry.length, entry.pid, entry.client, nil
		}
	}
	return Unlock, start, length, pid, client, nil
}

// purgeCreator removes entries created by creator plus everything granted
// through the same shared underlying File (clunk/drop). Cloned fids may
// share one underlying File via distinct wrappers; one Close releases the
// whole shared domain so no stale entry survives toward ENOLCK (F2).
func (t *LockTable) purgeCreator(creator *fidRef) {
	if creator == nil {
		return
	}
	shared := underlyingFile(creator.file)
	t.mu.Lock()
	defer t.mu.Unlock()
	removed := 0
	for fileID, list := range t.entries {
		kept := list[:0]
		for _, entry := range list {
			if entry.creator == creator || (shared != nil && entry.shared != nil && entry.shared == shared) {
				t.total--
				removed++
				continue
			}
			kept = append(kept, entry)
		}
		for i := len(kept); i < len(list); i++ {
			list[i] = lockEntry{}
		}
		if len(kept) == 0 {
			delete(t.entries, fileID)
		} else {
			t.entries[fileID] = kept
		}
	}
	if removed > 0 {
		t.broadcastLocked()
	}
}

// broadcastLocked wakes table waiters. The caller holds t.mu; a mutation
// that could unblock a waiter (grant, unlock, purge) closes the channel so
// every subscriber retries, then replaces it for the next generation.
func (t *LockTable) broadcastLocked() {
	close(t.wake)
	t.wake = make(chan struct{})
}

// waitForLock grants like tryLock, but a Blocked conflict waits for a table
// change or for ctx to end (flush/conn-end) instead of denying at once.
// Cancelled waits report Blocked with nothing added: the lock was not
// taken, and rejected input still leaves stored state unchanged.
func (t *LockTable) waitForLock(ctx context.Context, fileID uint64, client string, pid int, typ LockType, start, length uint64, creator *fidRef) (LockStatus, bool, error) {
	st, added, err := t.tryLock(fileID, client, pid, typ, start, length, creator)
	if st != LockStatusBlocked || err != nil {
		return st, added, err
	}
	for {
		t.mu.Lock()
		ch := t.wake
		t.mu.Unlock()
		// Re-check after subscribing: a change between the first
		// tryLock and the subscribe is seen here; a change after the
		// subscribe closes ch. No wakeup is missed either way.
		st, added, err := t.tryLock(fileID, client, pid, typ, start, length, creator)
		if st != LockStatusBlocked || err != nil {
			return st, added, err
		}
		select {
		case <-ctx.Done():
			return LockStatusBlocked, false, nil
		case <-ch:
		}
	}
}

// lockFileID derives the stable advisory-table key (QID Path) for ref.
func lockFileID(ref *fidRef) (uint64, error) {
	qid, _, _, err := ref.file.GetAttr(AttrMaskAll)
	if err != nil {
		return 0, err
	}
	return qid.Path, nil
}

// Test seams (exported for tether_test; creator=nil covers matrix/exhaustion
// guards; fid-bound purge is pinned at the server level via clunk/drop).
// TryLockTest grants or denies without a fid creator.
func (t *LockTable) TryLockTest(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockStatus, error) {
	st, _, err := t.tryLock(fileID, client, pid, typ, start, length, nil)
	return st, err
}

// GetLockTest answers GetLock without a fid creator.
func (t *LockTable) GetLockTest(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockType, uint64, uint64, int, string, error) {
	return t.getLock(fileID, client, pid, typ, start, length)
}

// Exported helpers for fsimpl/localfs (cannot name *fidRef). They use nil
// creator; handler-path entries carry the fidRef creator for clunk/drop
// purge. Double-consult (handler then Local) stays idempotent via covering.

// TableTryLock consults the global table (nil creator).
func TableTryLock(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockStatus, error) {
	st, _, err := GlobalLockTable.tryLock(fileID, client, pid, typ, start, length, nil)
	return st, err
}

// TableTryLockAdded consults the global table and reports whether THIS call
// added an entry; callers roll back only when added is true (F1).
func TableTryLockAdded(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockStatus, bool, error) {
	return GlobalLockTable.tryLock(fileID, client, pid, typ, start, length, nil)
}

// TableUnlock removes global-table entries for owner (nil-creator tolerant:
// removes by owner regardless of creator).
func TableUnlock(fileID uint64, client string, pid int, start, length uint64) error {
	return GlobalLockTable.unlock(fileID, client, pid, start, length)
}

// TableGetLock answers GetLock from the global table.
func TableGetLock(fileID uint64, client string, pid int, typ LockType, start, length uint64) (LockType, uint64, uint64, int, string, error) {
	return GlobalLockTable.getLock(fileID, client, pid, typ, start, length)
}

// underlyingFile unwraps lock-tracked wrappers to the shared backend File.
// Never nests (wrapForLocks skips wrapped Files); the loop is defensive.
func underlyingFile(f File) File {
	for {
		w, ok := f.(*lockTrackedFile)
		if !ok || w == nil {
			return f
		}
		f = w.File
	}
}

// UnwrapFile returns the backend File beneath a lockTrackedFile wrapper,
// or f itself when it is not wrapped. Backends must unwrap before any
// concrete type assertion: every walked fid is wrapped server-side, so a
// direct newDir.(*Local) assert panics on ordinary traffic (observed as
// Rlerror EFAULT on any 9P rename).
func UnwrapFile(f File) File {
	return underlyingFile(f)
}

// lockTrackedFile wraps a backend File so Close purges table grants created
// via its fid (covers both explicit clunk and connection-drop paths, which
// both flow through fidRef.DecRef -> File.Close).
type lockTrackedFile struct {
	File
	creator *fidRef
}

// Close purges table entries for creator, then delegates.
func (f *lockTrackedFile) Close() error {
	GlobalLockTable.purgeCreator(f.creator)
	if f.File == nil {
		return nil
	}
	return f.File.Close()
}

// fileLockGetter unwraps lockTrackedFile to preserve the LockGetter
// contract: embedding a File interface promotes only File methods, not the
// optional LockGetter, so a direct assertion on the wrapper would always
// fail and mask real backends (e.g. TestClientGetLock holder). Unwrap first.
func fileLockGetter(f File) (LockGetter, bool) {
	if t, ok := f.(*lockTrackedFile); ok {
		if t == nil || t.File == nil {
			return nil, false
		}
		g, ok := t.File.(LockGetter)
		return g, ok
	}
	g, ok := f.(LockGetter)
	return g, ok
}

// wrapForLocks wraps f once for creator; shared-File xattr fids must skip.
func wrapForLocks(f File, creator *fidRef) File {
	if f == nil || creator == nil {
		return f
	}
	if _, ok := f.(*lockTrackedFile); ok {
		return f
	}
	return &lockTrackedFile{File: f, creator: creator}
}
