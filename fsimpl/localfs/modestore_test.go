package localfs

// Exec-bit sidecar behavior pins (T2): chmod +x/-x roundtrip via the 9P
// surface, persistence across rename (keyed by file identity), .tether/
// invisibility over 9P, close-clean durability, and guard pins (rejected
// input leaves stored state unchanged, reads never create store dirs).
//
// The store seam itself (modeStore + Gneiss backend + lifecycle) is pinned
// at seam level in TestModeStoreSeam*; the 9P-surface tests below prove the
// wiring through Attach/Walk/GetAttr/SetAttr/RenameAt/Readdir.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Seinra/Tether/tether"
)

// walkToFile attaches to shareDir and walks to one entry.
func walkToFile(testingT *testing.T, shareDir string, name string) (tether.File, tether.File) {
	testingT.Helper()
	root, attachErr := Attacher(shareDir).Attach()
	if attachErr != nil {
		testingT.Fatal(attachErr)
	}
	_, walked, walkErr := root.Walk([]string{name})
	if walkErr != nil {
		root.Close()
		testingT.Fatal(walkErr)
	}
	return root, walked
}

// getExecutable reports whether GetAttr advertises any exec bit.
func getExecutable(testingT *testing.T, file tether.File) bool {
	testingT.Helper()
	_, _, attr, attrErr := file.GetAttr(tether.AttrMask{Mode: true})
	if attrErr != nil {
		testingT.Fatal(attrErr)
	}
	return attr.Mode.IsExecutable()
}

// setPermissions persists one permission set through the 9P surface.
func setPermissions(testingT *testing.T, file tether.File, permissions tether.FileMode) {
	testingT.Helper()
	setErr := file.SetAttr(
		tether.SetAttrMask{Permissions: true},
		tether.SetAttr{Permissions: permissions},
	)
	if setErr != nil {
		testingT.Fatalf("SetAttr(Permissions=%#o) = %v, want nil", uint32(permissions), setErr)
	}
}

// createShareFile stages one host-side file inside a fresh share.
func createShareFile(testingT *testing.T, shareDir string, name string, content string) string {
	testingT.Helper()
	fullPath := filepath.Join(shareDir, name)
	if writeErr := os.WriteFile(fullPath, []byte(content), 0666); writeErr != nil {
		testingT.Fatal(writeErr)
	}
	return fullPath
}

// TestModeStoreSeamPutGetDelete pins the modeStore seam at unit level: put
// is observable via get, delete removes the entry, and close/reopen keeps
// committed entries (fresh-share zero-setup: the DB file is created on open).
func TestModeStoreSeamPutGetDelete(t *testing.T) {
	shareDir := t.TempDir()
	store, openErr := storeForShareRoot(shareDir)
	if openErr != nil {
		t.Fatal(openErr)
	}
	databasePath := filepath.Join(shareDir, tetherDirName, execModesDBFileName)
	if _, statErr := os.Stat(databasePath); statErr != nil {
		t.Fatalf("fresh open did not create %s: %v", databasePath, statErr)
	}

	key := []byte{0, 0, 0, 7, 0, 0, 0, 0, 0, 0, 4, 2}
	if _, found := store.get(key); found {
		t.Fatal("get on empty store = found, want miss")
	}
	if putErr := store.put(key, 0755); putErr != nil {
		t.Fatal(putErr)
	}
	gotBits, found := store.get(key)
	if !found {
		t.Fatal("get after put = miss, want hit")
	}
	if gotBits&0111 == 0 {
		t.Fatalf("stored bits = %#o, want exec bits set", gotBits)
	}
	if putErr := store.put(key, 0644); putErr != nil {
		t.Fatal(putErr)
	}
	gotBits, found = store.get(key)
	if !found {
		t.Fatal("get after overwrite = miss, want hit")
	}
	if gotBits&0111 != 0 {
		t.Fatalf("stored bits after overwrite = %#o, want exec bits clear", gotBits)
	}
	if deleteErr := store.delete(key); deleteErr != nil {
		t.Fatal(deleteErr)
	}
	if _, found := store.get(key); found {
		t.Fatal("get after delete = hit, want miss")
	}
	// Deleting a missing entry is a no-op, never an error.
	if deleteErr := store.delete(key); deleteErr != nil {
		t.Fatalf("delete of missing entry = %v, want nil", deleteErr)
	}

	// Durability across close: committed entries survive reopen.
	if putErr := store.put(key, 0755); putErr != nil {
		t.Fatal(putErr)
	}
	if closeErr := CloseModeStores(); closeErr != nil {
		t.Fatal(closeErr)
	}
	reopened, reopenErr := storeForShareRoot(shareDir)
	if reopenErr != nil {
		t.Fatal(reopenErr)
	}
	t.Cleanup(func() { _ = CloseModeStores() })
	gotBits, found = reopened.get(key)
	if !found {
		t.Fatal("get after close/reopen = miss, want hit")
	}
	if gotBits&0111 == 0 {
		t.Fatalf("bits after close/reopen = %#o, want exec bits set", gotBits)
	}
}

// TestFreshShareZeroSetup proves T1/S4: a brand-new share with no .tether/
// accepts SetAttr and persists the bit with zero setup (the store creates
// its own dir + DB file on first write).
func TestFreshShareZeroSetup(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	if _, statErr := os.Stat(filepath.Join(shareDir, tetherDirName)); !os.IsNotExist(statErr) {
		t.Fatalf(".tether exists before any store touch: %v", statErr)
	}

	root, file := walkToFile(t, shareDir, "tool")
	defer root.Close()
	defer file.Close()
	setPermissions(t, file, 0755)
	if !getExecutable(t, file) {
		t.Error("GetAttr after SetAttr(0755) on a fresh share = non-exec, want exec")
	}
	databasePath := filepath.Join(shareDir, tetherDirName, execModesDBFileName)
	if _, statErr := os.Stat(databasePath); statErr != nil {
		t.Errorf("zero-setup did not create %s: %v", databasePath, statErr)
	}
	t.Cleanup(func() { _ = CloseModeStores() })
}

// TestExecModeRoundtripVia9P pins S4: chmod +x then -x through the 9P
// surface persists across lookups (fresh Walk + GetAttr each time).
func TestExecModeRoundtripVia9P(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, file := walkToFile(t, shareDir, "tool")
	defer root.Close()
	defer file.Close()

	setPermissions(t, file, 0755)
	if !getExecutable(t, file) {
		t.Error("GetAttr after SetAttr(0755) = non-exec, want exec")
	}

	// Fresh lookup: the bit must survive beyond the setting handle.
	_, relogged, walkErr := root.Walk([]string{"tool"})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	defer relogged.Close()
	if !getExecutable(t, relogged) {
		t.Error("GetAttr on fresh lookup after SetAttr(0755) = non-exec, want exec")
	}

	setPermissions(t, file, 0644)
	if getExecutable(t, file) {
		t.Error("GetAttr after SetAttr(0644) = exec, want non-exec")
	}
	_, reloggedPlain, walkErr := root.Walk([]string{"tool"})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	defer reloggedPlain.Close()
	if getExecutable(t, reloggedPlain) {
		t.Error("GetAttr on fresh lookup after SetAttr(0644) = exec, want non-exec")
	}
}

// TestExecModePersistsAcrossRename pins S4: the entry is keyed by file
// identity, so a rename keeps the stored bit. It also pins QID stability
// across rename (T3 regression pin, fits naturally here): the QID path is
// identity-derived, hence rename-stable.
func TestExecModePersistsAcrossRename(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, file := walkToFile(t, shareDir, "tool")
	defer root.Close()
	defer file.Close()

	setPermissions(t, file, 0644)
	beforeQID, _, _, attrErr := file.GetAttr(tether.AttrMask{Mode: true})
	if attrErr != nil {
		t.Fatal(attrErr)
	}
	if renameErr := root.RenameAt("tool", root, "renamed"); renameErr != nil {
		t.Fatalf("RenameAt(tool -> renamed) = %v, want nil", renameErr)
	}

	_, moved, walkErr := root.Walk([]string{"renamed"})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	defer moved.Close()
	if getExecutable(t, moved) {
		t.Error("GetAttr after rename of a -x file = exec, want non-exec (bit must travel with the file)")
	}
	afterQID, _, _, attrErr := moved.GetAttr(tether.AttrMask{Mode: true})
	if attrErr != nil {
		t.Fatal(attrErr)
	}
	if afterQID.Path != beforeQID.Path {
		t.Errorf("QID path across rename = %#x, want stable %#x", afterQID.Path, beforeQID.Path)
	}
}

// TestTetherHiddenFromWalk pins S2: the .tether/ dir is denied from 9P
// walk (and reserved at create/mkdir time), while the host dir exists.
func TestTetherHiddenFromWalk(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "visible.txt", "visible\n")
	if mkdirErr := os.Mkdir(filepath.Join(shareDir, tetherDirName), 0700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	createShareFile(t, shareDir, tetherDirName+"/inner.txt", "hidden\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, attachErr := Attacher(shareDir).Attach()
	if attachErr != nil {
		t.Fatal(attachErr)
	}
	defer root.Close()

	if _, _, walkErr := root.Walk([]string{tetherDirName}); walkErr == nil {
		t.Errorf("Walk([%q]) = nil, want error (store dir must be denied)", tetherDirName)
	}
	if _, _, walkErr := root.Walk([]string{tetherDirName, "inner.txt"}); walkErr == nil {
		t.Errorf("Walk([%q, inner.txt]) = nil, want error", tetherDirName)
	}
	// Create/Mkdir denial is pinned on a share WITHOUT a host .tether/ so
	// the tests stay RED-capable: pre-wiring, Create would succeed and
	// claim the reserved name (Mkdir likewise); post-wiring both are
	// denied by name even though nothing exists yet.
	freshShare := t.TempDir()
	freshRoot, freshAttachErr := Attacher(freshShare).Attach()
	if freshAttachErr != nil {
		t.Fatal(freshAttachErr)
	}
	defer freshRoot.Close()
	if _, _, _, createErr := freshRoot.Create(tetherDirName, tether.ReadWrite, 0644, tether.NoUID, tether.NoGID); createErr == nil {
		t.Errorf("Create(%q) on an empty share = nil, want error (reserved name)", tetherDirName)
	}
	if _, mkdirErr := freshRoot.Mkdir(tetherDirName, 0755, tether.NoUID, tether.NoGID); mkdirErr == nil {
		t.Errorf("Mkdir(%q) on an empty share = nil, want error (reserved name)", tetherDirName)
	}
	// The denial is name-based, not existence-based: the host dir is there.
	if _, statErr := os.Stat(filepath.Join(shareDir, tetherDirName)); statErr != nil {
		t.Errorf("host %s/ missing, denial must hide (not delete): %v", tetherDirName, statErr)
	}
	// Ordinary entries still walk fine (foundSeed guard against vacuous pass).
	if _, visible, walkErr := root.Walk([]string{"visible.txt"}); walkErr != nil {
		t.Errorf("Walk([visible.txt]) = %v, want nil", walkErr)
	} else {
		visible.Close()
	}
}

// TestTetherHiddenFromReaddir pins S2: the .tether/ dir never appears in
// 9P readdir listings, while ordinary entries do (foundSeed both ways).
func TestTetherHiddenFromReaddir(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "visible.txt", "visible\n")
	if mkdirErr := os.Mkdir(filepath.Join(shareDir, tetherDirName), 0700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	createShareFile(t, shareDir, tetherDirName+"/inner.txt", "hidden\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, attachErr := Attacher(shareDir).Attach()
	if attachErr != nil {
		t.Fatal(attachErr)
	}
	defer root.Close()
	if _, _, openErr := root.Open(tether.ReadOnly); openErr != nil {
		t.Fatal(openErr)
	}

	seen := map[string]bool{}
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
			seen[entry.Name] = true
		}
		offset = entries[len(entries)-1].Offset
	}
	if !seen["visible.txt"] {
		t.Error("Readdir missing visible.txt (foundSeed guard: listing itself is suspect)")
	}
	if seen[tetherDirName] {
		t.Errorf("Readdir exposed %q, want it hidden", tetherDirName)
	}
	if seen["inner.txt"] {
		t.Error("Readdir exposed inner.txt at top level, want only share entries")
	}
}

// TestModeStoreCloseClean pins S4 lifecycle: close is clean and durable —
// reopening the share observes the stored bit, double close is harmless,
// and no WAL lock leftovers remain in .tether/.
func TestModeStoreCloseClean(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")

	root, file := walkToFile(t, shareDir, "tool")
	setPermissions(t, file, 0644)
	file.Close()
	root.Close()
	if closeErr := CloseModeStores(); closeErr != nil {
		t.Fatalf("first CloseModeStores() = %v, want nil", closeErr)
	}
	if closeErr := CloseModeStores(); closeErr != nil {
		t.Fatalf("second CloseModeStores() = %v, want nil (idempotent)", closeErr)
	}

	locks, globErr := filepath.Glob(filepath.Join(shareDir, tetherDirName, "*.lock"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(locks) != 0 {
		t.Errorf("lock leftovers after close: %v, want none", locks)
	}

	// Reopen from scratch: the stored -x bit must still be there.
	secondRoot, secondFile := walkToFile(t, shareDir, "tool")
	defer secondRoot.Close()
	defer secondFile.Close()
	t.Cleanup(func() { _ = CloseModeStores() })
	if getExecutable(t, secondFile) {
		t.Error("GetAttr after close/reopen = exec, want durable non-exec")
	}
}

// TestFailedRenameLeavesExecBitsUnchanged is the rejected-input guard: a
// failed rename must leave the stored bit (and the content) untouched.
func TestFailedRenameLeavesExecBitsUnchanged(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "keep", "keep me\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, file := walkToFile(t, shareDir, "keep")
	defer root.Close()
	defer file.Close()
	setPermissions(t, file, 0755)

	if renameErr := root.RenameAt("missing", root, "keep"); renameErr == nil {
		t.Fatal("RenameAt(missing -> keep) = nil, want error")
	}
	if !getExecutable(t, file) {
		t.Error("GetAttr after failed rename = non-exec, want stored exec bit unchanged")
	}
	content, readErr := os.ReadFile(filepath.Join(shareDir, "keep"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(content) != "keep me\n" {
		t.Errorf("content after failed rename = %q, want unchanged", string(content))
	}
}

// TestUnlinkDropsSidecarEntry pins R3-005/F1: unlink GC through the 9P
// surface. Create + chmod +x + unlink must delete the sidecar entry
// (asserted by pre-captured identity key), and recreating the same path
// must observe fresh heuristic-or-default instead of stale exec.
// Both unlink paths (Remove and UnlinkAt) share the pre-unlink capture
// ordering, so both are pinned here.
func TestUnlinkDropsSidecarEntry(t *testing.T) {
	shareDir := t.TempDir()
	t.Cleanup(func() { _ = CloseModeStores() })
	absShare, absErr := filepath.Abs(shareDir)
	if absErr != nil {
		t.Fatal(absErr)
	}
	checkFreshDefault := func(testingT *testing.T, file tether.File, name string) {
		testingT.Helper()
		gotExec := getExecutable(testingT, file)
		if runtime.GOOS == "windows" {
			// No PATHEXT match, no shebang: heuristic abstains, and
			// the #123 default reports exec. A stale -x leak would
			// flip this to non-exec.
			if !gotExec {
				testingT.Errorf("fresh %s on windows = non-exec, want default exec (stale bit?)", name)
			}
			return
		}
		if gotExec {
			testingT.Errorf("fresh %s = exec, want non-exec (stale +x inherited)", name)
		}
	}

	// --- Remove() path ---
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	root, file := walkToFile(t, shareDir, "tool")
	setPermissions(t, file, 0755)
	if !getExecutable(t, file) {
		t.Fatal("GetAttr after SetAttr(0755) = non-exec, want exec")
	}
	fullPath := filepath.Join(shareDir, "tool")
	key, keyErr := fileIdentityKey(fullPath, false)
	if keyErr != nil {
		t.Fatal(keyErr)
	}
	file.Close()
	if err := file.(*Local).Remove(); err != nil {
		t.Fatalf("Remove() = %v, want nil", err)
	}
	store, storeErr := openStoreIfExists(absShare)
	if storeErr != nil {
		t.Fatal(storeErr)
	}
	if store != nil {
		if _, found := store.get(key); found {
			t.Error("sidecar entry survives Remove(), want GC by pre-captured key")
		}
	}
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	_, fresh, walkErr := root.Walk([]string{"tool"})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	checkFreshDefault(t, fresh, "tool")
	fresh.Close()
	root.Close()

	// --- UnlinkAt() path ---
	createShareFile(t, shareDir, "tool2", "plain content, no shebang\n")
	root2, file2 := walkToFile(t, shareDir, "tool2")
	setPermissions(t, file2, 0755)
	if !getExecutable(t, file2) {
		t.Fatal("GetAttr after SetAttr(0755) on tool2 = non-exec, want exec")
	}
	fullPath2 := filepath.Join(shareDir, "tool2")
	key2, keyErr := fileIdentityKey(fullPath2, false)
	if keyErr != nil {
		t.Fatal(keyErr)
	}
	file2.Close()
	if err := root2.UnlinkAt("tool2", 0); err != nil {
		t.Fatalf("UnlinkAt(tool2) = %v, want nil", err)
	}
	store2, storeErr := openStoreIfExists(absShare)
	if storeErr != nil {
		t.Fatal(storeErr)
	}
	if store2 != nil {
		if _, found := store2.get(key2); found {
			t.Error("sidecar entry survives UnlinkAt(), want GC by pre-captured key")
		}
	}
	createShareFile(t, shareDir, "tool2", "plain content, no shebang\n")
	_, fresh2, walkErr := root2.Walk([]string{"tool2"})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	checkFreshDefault(t, fresh2, "tool2")
	fresh2.Close()
	root2.Close()
}

// TestExecSidecarCloseRacesServing pins EX-R3-004: CloseModeStores racing
// serving must never panic, never data-race, and never surface a torn
// store. Workers hammer get/put through both a freshly resolved store
// and one long-lived stale reference held across closes, while the main
// goroutine cycles CloseModeStores + reopen. Run under -race.
func TestExecSidecarCloseRacesServing(t *testing.T) {
	shareDir := t.TempDir()
	t.Cleanup(func() { _ = CloseModeStores() })

	staleStore, openErr := storeForShareRoot(shareDir)
	if openErr != nil {
		t.Fatal(openErr)
	}
	seedKey := []byte{0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 4, 2}
	if putErr := staleStore.put(seedKey, 0755); putErr != nil {
		t.Fatal(putErr)
	}

	stopServing := make(chan struct{})
	var servingWaitGroup sync.WaitGroup
	var panicReportsMu sync.Mutex
	var panicReports []any
	var servingOps atomic.Int64
	for workerIndex := 0; workerIndex < 4; workerIndex++ {
		servingWaitGroup.Add(1)
		go func(workerID int) {
			defer servingWaitGroup.Done()
			defer func() {
				if panicValue := recover(); panicValue != nil {
					panicReportsMu.Lock()
					panicReports = append(panicReports, panicValue)
					panicReportsMu.Unlock()
				}
			}()
			workerKey := []byte{byte(workerID), 0, 0, 7, 0, 0, 0, 0, 0, 0, 4, 2}
			for {
				select {
				case <-stopServing:
					return
				default:
				}
				// Hammer the stale reference (closed under us by the
				// close cycles) and a freshly resolved store alike.
				_, _ = staleStore.get(seedKey)
				_ = staleStore.put(seedKey, 0755)
				servingOps.Add(1)
				currentStore, resolveErr := storeForShareRoot(shareDir)
				if resolveErr != nil {
					continue
				}
				_, _ = currentStore.get(workerKey)
				_ = currentStore.put(workerKey, 0755)
				servingOps.Add(1)
			}
		}(workerIndex)
	}

	for closeCycle := 0; closeCycle < 30; closeCycle++ {
		if closeErr := CloseModeStores(); closeErr != nil {
			t.Fatalf("close cycle %d: CloseModeStores() = %v, want nil", closeCycle, closeErr)
		}
		if _, reopenErr := storeForShareRoot(shareDir); reopenErr != nil {
			t.Fatalf("close cycle %d: reopen = %v, want nil", closeCycle, reopenErr)
		}
		runtime.Gosched()
	}
	close(stopServing)
	servingWaitGroup.Wait()

	if len(panicReports) != 0 {
		t.Fatalf("serving panicked during close cycles: %v", panicReports)
	}
	if servingOps.Load() == 0 {
		t.Fatal("workers performed no serving ops (foundSeed guard: stress was vacuous)")
	}

	// EX-R3-004 guarantee on the stale reference: the first close cycle
	// closed staleStore for good (reopens mint a new store object), so
	// reads miss and writes fail closed with the typed sentinel — never
	// a use of the closed DB.
	if _, found := staleStore.get(seedKey); found {
		t.Error("get on closed stale store = hit, want miss (fail-open)")
	}
	if putErr := staleStore.put(seedKey, 0755); !errors.Is(putErr, errModeStoreClosed) {
		t.Errorf("put on closed stale store = %v, want errModeStoreClosed", putErr)
	}
	if deleteErr := staleStore.delete(seedKey); !errors.Is(deleteErr, errModeStoreClosed) {
		t.Errorf("delete on closed stale store = %v, want errModeStoreClosed", deleteErr)
	}

	// The DB reopens clean after the race: a committed bit survives a
	// final close/reopen cycle.
	if closeErr := CloseModeStores(); closeErr != nil {
		t.Fatal(closeErr)
	}
	reopenedStore, reopenErr := storeForShareRoot(shareDir)
	if reopenErr != nil {
		t.Fatal(reopenErr)
	}
	if putErr := reopenedStore.put(seedKey, 0644); putErr != nil {
		t.Fatal(putErr)
	}
	if closeErr := CloseModeStores(); closeErr != nil {
		t.Fatal(closeErr)
	}
	finalStore, finalErr := storeForShareRoot(shareDir)
	if finalErr != nil {
		t.Fatal(finalErr)
	}
	finalBits, found := finalStore.get(seedKey)
	if !found {
		t.Fatal("get after final close/reopen = miss, want hit (durable bit)")
	}
	if finalBits&0111 != 0 {
		t.Fatalf("bits after final close/reopen = %#o, want exec bits clear", finalBits)
	}
}

// TestReadPathCreatesNoStoreDir guards lazy lifecycle: pure reads never
// materialize .tether/ on the host (the store opens on demand for reads
// only when its DB file already exists, and on writes).
func TestReadPathCreatesNoStoreDir(t *testing.T) {
	shareDir := t.TempDir()
	createShareFile(t, shareDir, "tool", "plain content, no shebang\n")
	t.Cleanup(func() { _ = CloseModeStores() })

	root, file := walkToFile(t, shareDir, "tool")
	defer root.Close()
	defer file.Close()
	if _, _, _, attrErr := file.GetAttr(tether.AttrMask{Mode: true}); attrErr != nil {
		t.Fatal(attrErr)
	}
	if _, statErr := os.Stat(filepath.Join(shareDir, tetherDirName)); !os.IsNotExist(statErr) {
		t.Errorf(".tether materialized by a pure read: %v (want absent)", statErr)
	}
}
