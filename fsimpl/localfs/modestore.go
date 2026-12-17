package localfs

// Exec-bit sidecar (exec-sidecar T1): a modeStore seam that persists 9P exec
// bits in a Gneiss embedded database because Windows has no exec bit to
// store them in (see internal/stat_windows.go: modeFromOS can only report).
//
// Layout (S2): one DB file per share-root, at
// <share-root>/.tether/execmodes.db, bucket "execmodes". Key =
// (VolumeSerial, FileID) bytes on Windows, (dev, ino) bytes on unix — both
// stable across rename, so entries travel with the file (S4). Value = the
// 9P permission bits at SetAttr time (uint32 big-endian); only the 0111
// exec portion is ever honored on the read path (S5 scope guard).
//
// Lifecycle: the registry below opens lazily per share-root — on first
// write via storeForShareRoot, on first read only via openStoreIfExists
// when the DB file already exists (pure reads never materialize .tether/).
// CloseModeStores closes every open DB; the embedding server (cmd/tether —
// follow-up, parent-owned) calls it on server stop. Gneiss commits
// synchronously per Update, so a closed DB reopens with all bits intact.
//
// GC: entries are dropped when their file is unlinked through the 9P
// surface (Remove/UnlinkAt). The caller captures the identity key BEFORE
// the host unlink runs (resolve -> unlink -> delete-by-key); capturing
// after the unlink could never resolve the key. A capture failure
// pre-unlink is fail-closed (the op returns the error, the file and its
// entry are kept, never silently leaked); the delete by the captured key
// stays best-effort (the unlink already won). Entries orphaned by
// out-of-band deletes accumulate; the sweep policy is a future open-by-ID
// validation pass, not implemented here.
//
// Plan-B note (per spec, paragraph only, not code): if Gneiss ever has to
// go, the seam admits a JSON-file backend with the same key/value layout,
// at the cost of atomicity (write-temp-then-rename per Put) and a full
// parse per open. Not built.

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Seinra/Tether/tether"
	gneiss "github.com/Seinra/gneiss/v2"
)

const (
	// tetherDirName is the hidden per-share dir holding the sidecar DB.
	// It is denied from 9P Walk/Readdir (S2 invisibility).
	tetherDirName = ".tether"
	// execModesBucket is the Gneiss bucket holding exec-bit entries.
	execModesBucket = "execmodes"
	// execModesDBFileName is the DB file inside tetherDirName.
	execModesDBFileName = "execmodes.db"
	// execBitMask is the honored portion of a stored mode (S5: exec only).
	execBitMask tether.FileMode = 0111
)

// errMissingShareRoot guards persistExecBits against hand-built Locals
// that bypass Attach (no share root to scope the sidecar to).
var errMissingShareRoot = errors.New("localfs: refusing exec-bit persist without a share root")

// errModeStoreClosed is returned by writes (put/delete) attempted on a
// store whose DB has been closed (EX-R3-004). Reads on a closed store
// report a miss instead (fail-open reads preserved).
var errModeStoreClosed = errors.New("localfs: exec-bit store is closed")

// modeStore is the seam the read/write paths program against. The only
// production backend is the Gneiss one below.
type modeStore interface {
	get(key []byte) (uint32, bool)
	put(key []byte, modeBits uint32) error
	delete(key []byte) error
	close() error
}

// gneissModeStore is the Gneiss backend. Values are uint32 big-endian;
// short/corrupt values read back as a miss (fail-open to defaults).
//
// EX-R3-004 (close-vs-serve race): mu + closed quiesce close against
// serving. get/put/delete hold RLock and check closed, so the DB is
// only ever used while open; close takes Lock, latches closed, and
// closes the DB after every in-flight op finishes. Lock order is
// registry (shareStores.mutex) -> store (mu), never reversed: store
// ops never take the registry lock, and CloseModeStores takes the
// registry lock before calling close. The lock is held only across
// the DB op itself.
type gneissModeStore struct {
	mu       sync.RWMutex
	closed   bool
	database *gneiss.DB
}

func (store *gneissModeStore) get(key []byte) (uint32, bool) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.closed { // EX-R3-004: closed store reads as a miss (fail-open).
		return 0, false
	}
	var found bool
	var modeBits uint32
	viewErr := store.database.View(func(tx *gneiss.Tx) error {
		bucket := tx.Bucket([]byte(execModesBucket))
		if bucket == nil {
			return nil
		}
		// Copy out: Get returns a slice valid only for the transaction.
		raw := append([]byte(nil), bucket.Get(key)...)
		if len(raw) != 4 {
			return nil
		}
		modeBits = binary.BigEndian.Uint32(raw)
		found = true
		return nil
	})
	if viewErr != nil {
		return 0, false
	}
	return modeBits, found
}

func (store *gneissModeStore) put(key []byte, modeBits uint32) error {
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.closed { // EX-R3-004: closed store rejects writes (fail-closed).
		return errModeStoreClosed
	}
	return store.database.Update(func(tx *gneiss.Tx) error {
		bucket, bucketErr := tx.CreateBucketIfNotExists([]byte(execModesBucket))
		if bucketErr != nil {
			return bucketErr
		}
		raw := make([]byte, 4)
		binary.BigEndian.PutUint32(raw, modeBits)
		return bucket.Put(key, raw)
	})
}

func (store *gneissModeStore) delete(key []byte) error {
	store.mu.RLock()
	defer store.mu.RUnlock()
	if store.closed { // EX-R3-004: closed store rejects writes (fail-closed).
		return errModeStoreClosed
	}
	return store.database.Update(func(tx *gneiss.Tx) error {
		bucket := tx.Bucket([]byte(execModesBucket))
		if bucket == nil {
			return nil
		}
		return bucket.Delete(key)
	})
}

// close latches the store closed and closes the DB once in-flight ops
// drain (EX-R3-004). Idempotent: a second close is a no-op success.
func (store *gneissModeStore) close() error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed {
		return nil
	}
	store.closed = true
	return store.database.Close()
}

// shareStores is the lazy per-share-root registry. Guarded by mutex; one
// open DB per root so Gneiss file locking never contends with itself.
var shareStores = struct {
	mutex  sync.Mutex
	byRoot map[string]*gneissModeStore
}{byRoot: map[string]*gneissModeStore{}}

// storeDatabasePath returns the DB file path for a share root.
func storeDatabasePath(shareRoot string) string {
	return filepath.Join(shareRoot, tetherDirName, execModesDBFileName)
}

// storeForShareRoot opens (creating dir + DB: zero-setup) or returns the
// cached store for shareRoot. Writers use this; failures propagate so a
// chmod that cannot persist reports an error instead of evaporating.
func storeForShareRoot(shareRoot string) (modeStore, error) {
	shareStores.mutex.Lock()
	defer shareStores.mutex.Unlock()
	if cached, ok := shareStores.byRoot[shareRoot]; ok {
		return cached, nil
	}
	if mkdirErr := os.MkdirAll(filepath.Join(shareRoot, tetherDirName), 0700); mkdirErr != nil {
		return nil, mkdirErr
	}
	database, openErr := gneiss.Open(storeDatabasePath(shareRoot), 0600, nil)
	if openErr != nil {
		return nil, openErr
	}
	store := &gneissModeStore{database: database}
	shareStores.byRoot[shareRoot] = store
	return store, nil
}

// openStoreIfExists returns the cached store, or opens the DB only when its
// file is already there. Absent DB means "no bits stored yet": nil, nil —
// readers must not materialize .tether/ on the host.
func openStoreIfExists(shareRoot string) (modeStore, error) {
	// EX-R3-002: mirror the persistExecBits guard on the read path.
	// An empty share root would resolve the DB relative to the
	// process cwd (.tether/execmodes.db), making pure reads
	// nondeterministic across working directories. Fail open to a
	// miss (heuristic-or-default), never consult cwd storage.
	if shareRoot == "" {
		return nil, nil
	}
	shareStores.mutex.Lock()
	defer shareStores.mutex.Unlock()
	if cached, ok := shareStores.byRoot[shareRoot]; ok {
		return cached, nil
	}
	if _, statErr := os.Stat(storeDatabasePath(shareRoot)); statErr != nil {
		return nil, nil
	}
	database, openErr := gneiss.Open(storeDatabasePath(shareRoot), 0600, nil)
	if openErr != nil {
		return nil, openErr
	}
	store := &gneissModeStore{database: database}
	shareStores.byRoot[shareRoot] = store
	return store, nil
}

// CloseModeStores closes every open sidecar DB. It is idempotent and safe
// for concurrent use. The embedding server calls it on server stop
// (follow-up in cmd/tether shutdown — parent-owned, T4); tests call it
// directly to prove close-clean durability.
func CloseModeStores() error {
	shareStores.mutex.Lock()
	defer shareStores.mutex.Unlock()
	var firstErr error
	for root, store := range shareStores.byRoot {
		if closeErr := store.close(); closeErr != nil && firstErr == nil {
			firstErr = closeErr
		}
		delete(shareStores.byRoot, root)
	}
	return firstErr
}

// isReservedStoreName reports the names denied over 9P to keep the sidecar
// hidden: the store dir itself (which also blocks deeper walks).
// EX-R3-003: the comparison folds case on every platform — on
// case-insensitive filesystems a differently-cased variant would
// otherwise bypass hiding and collide with the sidecar directory.
// A user directory named like the reserved store in any case is
// pathological; hiding it wins over serving it.
func isReservedStoreName(name string) bool {
	return strings.EqualFold(name, tetherDirName)
}

// overlayExecBits is the S3 read path for regular files: the stored bit
// wins; else the PATHEXT/shebang heuristic; else the #123 defaults (always
// report exec on Windows, unchanged base on unix). Non-regular files and
// any identity/store failure fall through to heuristic-or-default so a
// sidecar outage never breaks lookups (fail-open reads).
func overlayExecBits(mode tether.FileMode, shareRoot string, filePath string, fileInfo os.FileInfo) tether.FileMode {
	if !fileInfo.Mode().IsRegular() {
		return mode
	}
	if key, keyErr := fileIdentityKey(filePath, false); keyErr == nil {
		if store, storeErr := openStoreIfExists(shareRoot); storeErr == nil && store != nil {
			if modeBits, found := store.get(key); found {
				if tether.FileMode(modeBits)&execBitMask != 0 {
					return mode | execBitMask
				}
				return mode &^ execBitMask
			}
		}
	}
	if heuristicExec(filePath, fileInfo) {
		return mode | execBitMask
	}
	return defaultExecMode(mode)
}

// persistExecBits is the S3 write path: after a successful os.Chmod,
// record the requested exec state keyed by file identity. Only regular
// files are tracked (dirs/symlinks keep OS semantics). Errors propagate:
// a chmod the sidecar cannot persist must not report silent success.
func persistExecBits(shareRoot string, filePath string, permissions tether.FileMode) error {
	if shareRoot == "" {
		// Defensive: every Local carries its share root from Attach, so an
		// empty root means a hand-built Local outside the 9P surface.
		// Persisting against the process cwd would corrupt the wrong share.
		return errMissingShareRoot
	}
	stat, statErr := os.Lstat(filePath)
	if statErr != nil {
		return statErr
	}
	if !stat.Mode().IsRegular() {
		return nil
	}
	key, keyErr := fileIdentityKey(filePath, false)
	if keyErr != nil {
		return keyErr
	}
	store, storeErr := storeForShareRoot(shareRoot)
	if storeErr != nil {
		return storeErr
	}
	return store.put(key, uint32(permissions)&07777)
}

// preUnlinkExecKey captures the sidecar identity key for filePath BEFORE
// the host unlink runs. It returns (nil, nil) when no GC applies (empty
// share root, or a non-regular file the store never tracks) so the caller
// can unlink without further work. A non-nil error means the identity
// could not be captured: the caller must NOT unlink and must surface the
// error (fail closed — keep the entry, never silently leak).
func preUnlinkExecKey(shareRoot string, filePath string) ([]byte, error) {
	if shareRoot == "" {
		return nil, nil
	}
	stat, statErr := os.Lstat(filePath)
	if statErr != nil {
		return nil, statErr
	}
	if !stat.Mode().IsRegular() {
		return nil, nil
	}
	key, keyErr := fileIdentityKey(filePath, stat.IsDir())
	if keyErr != nil {
		return nil, keyErr
	}
	return key, nil
}

// deleteExecBitsByKey drops one entry by its already-captured identity
// key. Best-effort: the unlink already won, so failures are swallowed —
// orphans stay covered by the documented sweep policy.
func deleteExecBitsByKey(shareRoot string, key []byte) {
	if shareRoot == "" || len(key) == 0 {
		return
	}
	store, storeErr := openStoreIfExists(shareRoot)
	if storeErr != nil || store == nil {
		return
	}
	_ = store.delete(key)
}
