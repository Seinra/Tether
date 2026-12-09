package localfs

import (
	"os"

	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/p9"
	"golang.org/x/sys/windows"
)

func umask(_ int) int {
	return 0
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
	return x, nil
}

// lock implements p9.File.Lock via the server-side advisory table.
// ENOSYS stub retired on this path only: the table verdict is authoritative
// on Windows (no kernel POSIX lane). Unlock is permissive here (ignores
// not-held) for handler+Local double-delegate idempotence; rejection of a
// genuinely non-held Unlock is enforced at the p9 table/handler layer
// (TableUnlock/Handler return EINVAL with state unchanged). Invalid types
// are rejected with EINVAL without mutating stored state.
func (l *Local) lock(pid int, locktype p9.LockType, flags p9.LockFlags, start, length uint64, client string) (p9.LockStatus, error) {
	if locktype != p9.ReadLock && locktype != p9.WriteLock && locktype != p9.Unlock {
		return p9.LockStatusError, linux.EINVAL
	}
	fileID, err := localFileID(l)
	if err != nil {
		return p9.LockStatusError, err
	}
	if locktype == p9.Unlock {
		_ = p9.TableUnlock(fileID, client, pid, start, length)
		return p9.LockStatusOK, nil
	}
	status, err := p9.TableTryLock(fileID, client, pid, locktype, start, length)
	if err != nil {
		return p9.LockStatusError, err
	}
	return status, nil
}
