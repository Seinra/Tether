package localfs

import (
	"os"

	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
	"golang.org/x/sys/windows"
)

func umask(_ int) int {
	return 0
}

// splitmix64 finalizer constants for mixVolumeFileIndex.
const (
	splitmixGamma = 0x9E3779B97F4A7C15
	splitmixMul1  = 0xBF58476D1CE4E5B9
	splitmixMul2  = 0x94D049BB133111EB
)

// mixVolumeFileIndex projects the exact (volumeSerial, fileIndex)
// identity into the 64-bit QID path space. LT-R3-qid-path-alias:
// FileIndex alone collides across volumes (each NTFS volume
// allocates indexes independently), conflating unrelated files in
// the lock table and the guest's inode identity. The volume
// serial is obtained from the same GetFileInformationByHandle call
// localToQid already makes — zero extra syscalls. Owner HITL #7
// approved 2026-12-17; unix keeps its injective dev+ino packing.
// Collision risk is birthday-bounded over simultaneously-live
// locked files (the lock table is entry-capped), negligible at
// 64 bits; determinism and rename-stability are preserved because
// both inputs are stable per file.
func mixVolumeFileIndex(volumeSerial uint32, fileIndex uint64) uint64 {
	mixed := fileIndex ^ (uint64(volumeSerial) * splitmixGamma)
	mixed ^= mixed >> 30
	mixed *= splitmixMul1
	mixed ^= mixed >> 27
	mixed *= splitmixMul2
	mixed ^= mixed >> 31
	return mixed
}

func localToQid(path string, info os.FileInfo) (uint64, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}

	var (
		access uint32 // none; we only need metadata
		// Final flag set for metadata opens (T1): access NONE (metadata
		// only), share READ|WRITE|DELETE. FILE_SHARE_DELETE is required so
		// a lookup never blocks a later composer rename/replace on NTFS;
		// pre-existing READ/WRITE sharing is kept.
		sharemode  uint32 = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
		createmode uint32 = windows.OPEN_EXISTING
		attribute  uint32 = windows.FILE_ATTRIBUTE_NORMAL
	)
	if info.IsDir() {
		attribute = windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	fd, err := windows.CreateFile(pathPtr, access, sharemode, nil, createmode, attribute, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(fd)

	fi := &windows.ByHandleFileInformation{}
	if err = windows.GetFileInformationByHandle(fd, fi); err != nil {
		return 0, err
	}

	x := uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow)
	return mixVolumeFileIndex(fi.VolumeSerialNumber, x), nil
}

// lock implements tether.File.Lock via the server-side advisory table.
// ENOSYS stub retired on this path only: the table verdict is authoritative
// on Windows (no kernel POSIX lane). Unlock is permissive here (ignores
// not-held) for handler+Local double-delegate idempotence; rejection of a
// genuinely non-held Unlock is enforced at the tether table/handler layer
// (TableUnlock/Handler return EINVAL with state unchanged). Invalid types
// are rejected with EINVAL without mutating stored state.
func (l *Local) lock(pid int, locktype tether.LockType, flags tether.LockFlags, start, length uint64, client string) (tether.LockStatus, error) {
	if locktype != tether.ReadLock && locktype != tether.WriteLock && locktype != tether.Unlock {
		return tether.LockStatusError, linux.EINVAL
	}
	fileID, err := localFileID(l)
	if err != nil {
		return tether.LockStatusError, err
	}
	if locktype == tether.Unlock {
		_ = tether.TableUnlock(fileID, client, pid, start, length)
		return tether.LockStatusOK, nil
	}
	status, err := tether.TableTryLock(fileID, client, pid, locktype, start, length)
	if err != nil {
		return tether.LockStatusError, err
	}
	return status, nil
}
