// Copyright 2018 The gVisor Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package localfs exposes the host's local file system as a p9.File.
package localfs

import (
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/internal"
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/p9"
)

type attacher struct {
	root string
}

var (
	_ p9.Attacher = &attacher{}
)

// RootAttacher attaches at the host file system's root.
func RootAttacher() p9.Attacher {
	return &attacher{root: "/"}
}

// Attacher returns an attacher that exposes files under root.
func Attacher(root string) p9.Attacher {
	if len(root) == 0 {
		root = "/"
	}
	return &attacher{root: root}
}

// Attach implements p9.Attacher.Attach.
func (a *attacher) Attach() (p9.File, error) {
	umask(0)
	// Absolute share root scopes the exec-bit sidecar DB
	// (<root>/.tether/execmodes.db) and travels with every Local.
	shareRoot, shareErr := filepath.Abs(a.root)
	if shareErr != nil {
		return nil, shareErr
	}
	return &Local{path: a.root, shareRoot: shareRoot}, nil
}

// Local is a p9.File.
type Local struct {
	p9.DefaultWalkGetAttr
	templatefs.NoopFile

	path string
	// shareRoot is the absolute share root from Attach, propagated to
	// every derived Local. It scopes the exec-bit sidecar store.
	shareRoot string
	file      *os.File
	mode      p9.OpenFlags
}

var (
	_ p9.File = &Local{}
)

// info constructs a QID for this file.
func (l *Local) info() (p9.QID, os.FileInfo, error) {
	var (
		qid p9.QID
		fi  os.FileInfo
		err error
	)

	// Stat the file.
	if l.file != nil {
		fi, err = l.file.Stat()
	} else {
		fi, err = os.Lstat(l.path)
	}
	if err != nil {
		return qid, nil, err
	}

	// Construct the QID type.
	qid.Type = p9.ModeFromOS(fi.Mode()).QIDType()

	// Save the path from the Ino.
	ninePath, err := localToQid(l.path, fi)
	if err != nil {
		return qid, nil, err
	}

	qid.Path = ninePath

	return qid, fi, nil
}

// Walk implements p9.File.Walk.
func (l *Local) Walk(names []string) ([]p9.QID, p9.File, error) {
	var qids []p9.QID
	last := &Local{path: l.path, shareRoot: l.shareRoot}

	// A walk with no names is a copy of self.
	if len(names) == 0 {
		return nil, last, nil
	}

	for _, name := range names {
		// The sidecar dir is denied from 9P walk (S2 invisibility):
		// conceal it as nonexistent. Checked per component so deeper
		// walks (a, .tether, x) fail too.
		if isReservedStoreName(name) {
			return nil, nil, linux.ENOENT
		}
		child := &Local{path: path.Join(last.path, name), shareRoot: l.shareRoot}
		qid, _, err := child.info()
		if err != nil {
			return nil, nil, err
		}
		qids = append(qids, qid)
		last = child
	}
	return qids, last, nil
}

// FSync implements p9.File.FSync.
func (l *Local) FSync() error {
	return l.file.Sync()
}

// GetAttr implements p9.File.GetAttr.
//
// Not fully implemented.
func (l *Local) GetAttr(req p9.AttrMask) (p9.QID, p9.AttrMask, p9.Attr, error) {
	qid, fi, err := l.info()
	if err != nil {
		return qid, p9.AttrMask{}, p9.Attr{}, err
	}

	stat := internal.InfoToStat(fi)
	// Exec-bit sidecar read path (S3): the stored bit wins, else the
	// PATHEXT/shebang heuristic, else the #123 defaults. Unix is
	// unaffected (real exec bits, heuristic abstains, default is base).
	mode := overlayExecBits(p9.FileMode(stat.Mode), l.shareRoot, l.path, fi)
	attr := &p9.Attr{
		Mode:             mode,
		UID:              p9.UID(stat.Uid),
		GID:              p9.GID(stat.Gid),
		NLink:            p9.NLink(stat.Nlink),
		RDev:             p9.Dev(stat.Rdev),
		Size:             uint64(stat.Size),
		BlockSize:        uint64(stat.Blksize),
		Blocks:           uint64(stat.Blocks),
		ATimeSeconds:     uint64(stat.Atim.Sec),
		ATimeNanoSeconds: uint64(stat.Atim.Nsec),
		MTimeSeconds:     uint64(stat.Mtim.Sec),
		MTimeNanoSeconds: uint64(stat.Mtim.Nsec),
		CTimeSeconds:     uint64(stat.Ctim.Sec),
		CTimeNanoSeconds: uint64(stat.Ctim.Nsec),
	}
	return qid, req, *attr, nil
}

// Close implements p9.File.Close.
func (l *Local) Close() error {
	if l.file != nil {
		// We don't set l.file = nil, as Close is called by servers
		// only in Clunk. Clunk should release the last (direct)
		// reference to this file.
		return l.file.Close()
	}
	return nil
}

// Open implements p9.File.Open.
//
// Data-open share set (T1): READ|WRITE|DELETE via openLocalFile — see
// rename_windows.go (Windows) / rename_unix.go (passthrough) for the
// per-site flag sets.
func (l *Local) Open(mode p9.OpenFlags) (p9.QID, uint32, error) {
	qid, _, err := l.info()
	if err != nil {
		return qid, 0, err
	}

	// Do the actual open.
	// Windows gain FILE_SHARE_DELETE here (Go's os.OpenFile only shares
	// READ|WRITE); Linux stays os.OpenFile byte-identical.
	f, err := openLocalFile(l.path, int(mode), 0)
	if err != nil {
		return qid, 0, err
	}
	l.file = f
	l.mode = mode

	return qid, 0, nil
}

// ReadAt implements p9.File.ReadAt.
func (l *Local) ReadAt(p []byte, offset int64) (int, error) {
	return l.file.ReadAt(p, offset)
}

// Lock implements p9.File.Lock.
func (l *Local) Lock(pid int, locktype p9.LockType, flags p9.LockFlags, start, length uint64, client string) (p9.LockStatus, error) {
	return l.lock(pid, locktype, flags, start, length, client)
}

// WriteAt implements p9.File.WriteAt.
func (l *Local) WriteAt(p []byte, offset int64) (int, error) {
	// Go's (*os.File).WriteAt unconditionally returns an unexported error
	// when the file was opened with os.O_APPEND.
	if int(l.mode)&os.O_APPEND != 0 {
		return l.file.Write(p)
	}
	return l.file.WriteAt(p, offset)
}

// Create implements p9.File.Create.
//
// Data-open share set (T1): READ|WRITE|DELETE via openLocalFile — see
// rename_windows.go (Windows) / rename_unix.go (passthrough).
func (l *Local) Create(name string, mode p9.OpenFlags, permissions p9.FileMode, _ p9.UID, _ p9.GID) (p9.File, p9.QID, uint32, error) {
	// The sidecar dir name is reserved: creating it would collide with
	// (and break) the exec-bit store for this share.
	if isReservedStoreName(name) {
		return nil, p9.QID{}, 0, linux.EPERM
	}
	newName := path.Join(l.path, name)
	// Windows gain FILE_SHARE_DELETE here (Go's os.OpenFile only shares
	// READ|WRITE); Linux stays os.OpenFile byte-identical.
	f, err := openLocalFile(newName, int(mode)|os.O_CREATE|os.O_EXCL, os.FileMode(permissions))
	if err != nil {
		return nil, p9.QID{}, 0, err
	}

	l2 := &Local{path: newName, shareRoot: l.shareRoot, file: f, mode: mode}
	qid, _, err := l2.info()
	if err != nil {
		l2.Close()
		return nil, p9.QID{}, 0, err
	}
	return l2, qid, 0, nil
}

// Mkdir implements p9.File.Mkdir.
//
// Not properly implemented.
func (l *Local) Mkdir(name string, permissions p9.FileMode, _ p9.UID, _ p9.GID) (p9.QID, error) {
	// Reserved like Create above: the store dir must never be shadowed.
	if isReservedStoreName(name) {
		return p9.QID{}, linux.EPERM
	}
	if err := os.Mkdir(path.Join(l.path, name), os.FileMode(permissions)); err != nil {
		return p9.QID{}, err
	}

	// Blank QID.
	return p9.QID{}, nil
}

// Symlink implements p9.File.Symlink.
//
// Not properly implemented.
func (l *Local) Symlink(oldname string, newname string, _ p9.UID, _ p9.GID) (p9.QID, error) {
	if err := os.Symlink(oldname, path.Join(l.path, newname)); err != nil {
		return p9.QID{}, err
	}

	// Blank QID.
	return p9.QID{}, nil
}

// Link implements p9.File.Link.
//
// Not properly implemented.
func (l *Local) Link(target p9.File, newname string) error {
	tl, ok := p9.UnwrapFile(target).(*Local)
	if !ok || tl == nil {
		return linux.EINVAL
	}
	return os.Link(tl.path, path.Join(l.path, newname))
}

// RenameAt implements p9.File.RenameAt.
//
// Windows: POSIX rename by handle (SetFileInformationByHandle +
// replace-existing, same volume) with os.Rename fallback for
// out-of-volume moves (T2; see rename_windows.go). Linux stays os.Rename
// byte-identical (see rename_unix.go).
func (l *Local) RenameAt(oldName string, newDir p9.File, newName string) error {
	nl, ok := p9.UnwrapFile(newDir).(*Local)
	if !ok || nl == nil {
		return linux.EINVAL
	}
	oldPath := path.Join(l.path, oldName)
	newPath := path.Join(nl.path, newName)

	return renameFile(oldPath, newPath)
}

// Readlink implements p9.File.Readlink.
//
// Not properly implemented.
func (l *Local) Readlink() (string, error) {
	return os.Readlink(l.path)
}

// Renamed implements p9.File.Renamed.
//
// A notification with no error channel: a foreign parent is ignored
// (path kept) instead of crashing the server.
func (l *Local) Renamed(parent p9.File, newName string) {
	if pl, ok := p9.UnwrapFile(parent).(*Local); ok && pl != nil {
		l.path = path.Join(pl.path, newName)
	}
}

// SetAttr implements p9.File.SetAttr.
func (l *Local) SetAttr(valid p9.SetAttrMask, attr p9.SetAttr) error {
	// CTime cannot be set, but Linux sends it along with other fields --
	// e.g. when truncate(2) is called -- so accept and ignore it.
	supported := p9.SetAttrMask{
		Permissions:        true,
		UID:                true,
		GID:                true,
		Size:               true,
		MTime:              true,
		CTime:              true,
		ATime:              true,
		ATimeNotSystemTime: true,
		MTimeNotSystemTime: true,
	}
	if !valid.IsSubsetOf(supported) {
		return linux.ENOSYS
	}

	// Perform Size, ATime/MTime, and UID/GID before Permissions so that:
	// 1. A single SetAttr call that both modifies size/timestamps and
	//    removes write permissions (e.g., chmod 0) does not fail its own
	//    truncate or chtimes.
	// 2. Chmod runs last so setuid/setgid bits are not cleared by truncate
	//    or chown.
	if valid.Size {
		if err := os.Truncate(l.path, int64(attr.Size)); err != nil {
			return err
		}
	}
	if valid.ATime || valid.MTime {
		// Chtimes leaves a time unchanged if it is the zero time.
		var atime, mtime time.Time
		now := time.Now()
		if valid.ATime {
			atime = now
			if valid.ATimeNotSystemTime {
				atime = time.Unix(int64(attr.ATimeSeconds), int64(attr.ATimeNanoSeconds))
			}
		}
		if valid.MTime {
			mtime = now
			if valid.MTimeNotSystemTime {
				mtime = time.Unix(int64(attr.MTimeSeconds), int64(attr.MTimeNanoSeconds))
			}
		}
		if err := os.Chtimes(l.path, atime, mtime); err != nil {
			return err
		}
	}
	if valid.UID || valid.GID {
		uid, gid := -1, -1
		if valid.UID {
			uid = int(attr.UID)
		}
		if valid.GID {
			gid = int(attr.GID)
		}
		if err := os.Chown(l.path, uid, gid); err != nil {
			return err
		}
	}
	if valid.Permissions {
		// OSMode moves the setuid, setgid and sticky bits into the
		// positions os.Chmod expects.
		if err := os.Chmod(l.path, attr.Permissions.Permissions().OSMode()); err != nil {
			return err
		}
		// Exec-bit sidecar write path (S3): persist the requested exec
		// state keyed by file identity. A chmod the store cannot keep
		// must report failure, not evaporate silently.
		if err := persistExecBits(l.shareRoot, l.path, attr.Permissions.Permissions()); err != nil {
			return err
		}
	}
	return nil
}

// Remove implements p9.File.Remove.
func (l *Local) Remove() error {
	// GC ordering (F1): capture the sidecar identity BEFORE the host
	// unlink. A capture failure is fail-closed — surface it, keep the
	// file and its entry, never unlink into a silent leak.
	key, keyErr := preUnlinkExecKey(l.shareRoot, l.path)
	if keyErr != nil {
		return keyErr
	}
	if err := os.Remove(l.path); err != nil {
		return err
	}
	// The unlink won: delete by the captured key, best-effort.
	deleteExecBitsByKey(l.shareRoot, key)
	return nil
}

// UnlinkAt implements p9.File.UnlinkAt
func (l *Local) UnlinkAt(name string, flags uint32) error {
	// Construct the full path
	fullPath := filepath.Join(l.path, name)

	// GC ordering (F1), same as Remove: capture BEFORE the host unlink,
	// fail closed on capture error, delete by key after the unlink wins.
	key, keyErr := preUnlinkExecKey(l.shareRoot, fullPath)
	if keyErr != nil {
		return keyErr
	}
	// Remove the file or directory
	if err := os.Remove(fullPath); err != nil {
		return err
	}
	deleteExecBitsByKey(l.shareRoot, key)
	return nil
}
