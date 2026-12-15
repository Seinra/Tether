// Copyright 2026 The Tether Authors.
//
// Shared advisory-lock helpers for Local (both GOOS). FileID derivation +
// LockGetter via the server-side table.

package localfs

import (
	"os"

	"github.com/Seinra/Tether/tether"
)

// localFileID derives the stable advisory-table key (QID Path) for l.
// Prefers the open file's stat; falls back to Lstat on the path (covers
// not-yet-opened Windows locks). Same derivation as GetAttr/info, hence
// coherent with the tether handler's lockFileID (QID Path: hardlink/rename
// coherent, stable across FIDs).
func localFileID(l *Local) (uint64, error) {
	if l == nil {
		return 0, os.ErrInvalid
	}
	if l.file != nil {
		if fi, err := l.file.Stat(); err == nil {
			if q, err := localToQid(l.path, fi); err == nil {
				return q, nil
			}
		}
	}
	fi, err := os.Lstat(l.path)
	if err != nil {
		return 0, err
	}
	return localToQid(l.path, fi)
}

// GetLock implements tether.LockGetter via the server-side table.
func (l *Local) GetLock(pid int, locktype tether.LockType, start, length uint64, client string) (tether.LockType, uint64, uint64, int, string, error) {
	fileID, err := localFileID(l)
	if err != nil {
		return tether.Unlock, 0, 0, 0, "", err
	}
	return tether.TableGetLock(fileID, client, pid, locktype, start, length)
}
