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

// Package localfs exposes the host's local file system as a tether.File.
package localfs

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/internal"
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

type attacher struct {
	root string
}

var (
	_ tether.Attacher = &attacher{}
)

// RootAttacher attaches at the host file system's root.
func RootAttacher() tether.Attacher {
	return &attacher{root: "/"}
}

// Attacher returns an attacher that exposes files under root.
func Attacher(root string) tether.Attacher {
	if len(root) == 0 {
		root = "/"
	}
	return &attacher{root: root}
}

// stripLongPathPrefix converts a Win32 long-path-prefixed root
// (`\\?\C:\...` or `\\?\UNC\server\share`) to its plain form.
// The prefix forbids path normalization, but Walk and friends join
// child names with the slash-based path package — the mixed
// separators that produces are rejected by CreateFile. Plain paths
// keep working through Go's own traversal; share roots beyond
// plain-path limits are outside supported scope (documented).
func stripLongPathPrefix(root string) string {
	if strings.HasPrefix(root, `\\?\UNC\`) {
		return `\\` + strings.TrimPrefix(root, `\\?\UNC\`)
	}
	if strings.HasPrefix(root, `\\?\`) {
		return strings.TrimPrefix(root, `\\?\`)
	}
	return root
}

// Attach implements tether.Attacher.Attach.
func (a *attacher) Attach() (tether.File, error) {
	umask(0)
	root := stripLongPathPrefix(a.root)
	// Absolute share root scopes the exec-bit sidecar DB
	// (<root>/.tether/execmodes.db) and travels with every Local.
	shareRoot, shareErr := filepath.Abs(root)
	if shareErr != nil {
		return nil, shareErr
	}
	return &Local{path: root, shareRoot: shareRoot}, nil
}

// Local is a tether.File.
type Local struct {
	tether.DefaultWalkGetAttr
	templatefs.NoopFile

	path string
	// shareRoot is the absolute share root from Attach, propagated to
	// every derived Local. It scopes the exec-bit sidecar store.
	shareRoot string
	file      *os.File
	mode      tether.OpenFlags
}

var (
	_ tether.File = &Local{}
)

// info constructs a QID for this file.
func (l *Local) info() (tether.QID, os.FileInfo, error) {
	var (
		qid tether.QID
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
	qid.Type = tether.ModeFromOS(fi.Mode()).QIDType()

	// Save the path from the Ino.
	ninePath, err := localToQid(l.path, fi)
	if err != nil {
		return qid, nil, err
	}

	qid.Path = ninePath

	return qid, fi, nil
}

// Walk implements tether.File.Walk.
func (l *Local) Walk(names []string) ([]tether.QID, tether.File, error) {
	var qids []tether.QID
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

// FSync implements tether.File.FSync.
func (l *Local) FSync() error {
	return l.file.Sync()
}

// GetAttr implements tether.File.GetAttr.
//
// Not fully implemented.
func (l *Local) GetAttr(req tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	qid, fi, err := l.info()
	if err != nil {
		return qid, tether.AttrMask{}, tether.Attr{}, err
	}

	stat := internal.InfoToStat(fi)
	// Exec-bit sidecar read path (S3): the stored bit wins, else the
	// PATHEXT/shebang heuristic, else the #123 defaults. Unix is
	// unaffected (real exec bits, heuristic abstains, default is base).
	mode := overlayExecBits(tether.FileMode(stat.Mode), l.shareRoot, l.path, fi)
	attr := &tether.Attr{
		Mode:             mode,
		UID:              tether.UID(stat.Uid),
		GID:              tether.GID(stat.Gid),
		NLink:            tether.NLink(stat.Nlink),
		RDev:             tether.Dev(stat.Rdev),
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

// Close implements tether.File.Close.
func (l *Local) Close() error {
	if l.file != nil {
		// We don't set l.file = nil, as Close is called by servers
		// only in Clunk. Clunk should release the last (direct)
		// reference to this file.
		return l.file.Close()
	}
	return nil
}

// Open implements tether.File.Open.
//
// Data-open share set (T1): READ|WRITE|DELETE via openLocalFile — see
// rename_windows.go (Windows) / rename_unix.go (passthrough) for the
// per-site flag sets.
func (l *Local) Open(mode tether.OpenFlags) (tether.QID, uint32, error) {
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

// ReadAt implements tether.File.ReadAt.
func (l *Local) ReadAt(p []byte, offset int64) (int, error) {
	return l.file.ReadAt(p, offset)
}

// Lock implements tether.File.Lock.
func (l *Local) Lock(pid int, locktype tether.LockType, flags tether.LockFlags, start, length uint64, client string) (tether.LockStatus, error) {
	return l.lock(pid, locktype, flags, start, length, client)
}

// WriteAt implements tether.File.WriteAt.
func (l *Local) WriteAt(p []byte, offset int64) (int, error) {
	// Go's (*os.File).WriteAt unconditionally returns an unexported error
	// when the file was opened with os.O_APPEND.
	if int(l.mode)&os.O_APPEND != 0 {
		return l.file.Write(p)
	}
	return l.file.WriteAt(p, offset)
}

// Create implements tether.File.Create.
//
// Data-open share set (T1): READ|WRITE|DELETE via openLocalFile — see
// rename_windows.go (Windows) / rename_unix.go (passthrough).
func (l *Local) Create(name string, mode tether.OpenFlags, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.File, tether.QID, uint32, error) {
	// The sidecar dir name is reserved: creating it would collide with
	// (and break) the exec-bit store for this share.
	if isReservedStoreName(name) {
		return nil, tether.QID{}, 0, linux.EPERM
	}
	newName := path.Join(l.path, name)
	// Windows gain FILE_SHARE_DELETE here (Go's os.OpenFile only shares
	// READ|WRITE); Linux stays os.OpenFile byte-identical.
	f, err := openLocalFile(newName, int(mode)|os.O_CREATE|os.O_EXCL, os.FileMode(permissions))
	if err != nil {
		return nil, tether.QID{}, 0, err
	}

	l2 := &Local{path: newName, shareRoot: l.shareRoot, file: f, mode: mode}
	qid, _, err := l2.info()
	if err != nil {
		l2.Close()
		return nil, tether.QID{}, 0, err
	}
	return l2, qid, 0, nil
}

// Mkdir implements tether.File.Mkdir.
//
// Not properly implemented.
func (l *Local) Mkdir(name string, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.QID, error) {
	// Reserved like Create above: the store dir must never be shadowed.
	if isReservedStoreName(name) {
		return tether.QID{}, linux.EPERM
	}
	if err := os.Mkdir(path.Join(l.path, name), os.FileMode(permissions)); err != nil {
		return tether.QID{}, err
	}

	// Blank QID.
	return tether.QID{}, nil
}

// Symlink implements tether.File.Symlink.
//
// Not properly implemented.
func (l *Local) Symlink(oldname string, newname string, _ tether.UID, _ tether.GID) (tether.QID, error) {
	if isReservedStoreName(newname) {
		return tether.QID{}, linux.EPERM
	}
	if err := os.Symlink(oldname, path.Join(l.path, newname)); err != nil {
		return tether.QID{}, err
	}

	// Blank QID.
	return tether.QID{}, nil
}

// Link implements tether.File.Link.
//
// Not properly implemented.
func (l *Local) Link(target tether.File, newname string) error {
	if isReservedStoreName(newname) {
		return linux.EPERM
	}
	tl, ok := tether.UnwrapFile(target).(*Local)
	if !ok || tl == nil {
		return linux.EINVAL
	}
	return os.Link(tl.path, path.Join(l.path, newname))
}

// RenameAt implements tether.File.RenameAt.
//
// Windows: POSIX rename by handle (SetFileInformationByHandle +
// replace-existing, same volume) with os.Rename fallback for
// out-of-volume moves (T2; see rename_windows.go). Linux stays os.Rename
// byte-identical (see rename_unix.go).
func (l *Local) RenameAt(oldName string, newDir tether.File, newName string) error {
	// Reserved names are denied on both sides: renaming onto the
	// sidecar dir would collide with it, renaming it away over 9P
	// would move live sidecar state out from under the server.
	if isReservedStoreName(oldName) || isReservedStoreName(newName) {
		return linux.EPERM
	}
	nl, ok := tether.UnwrapFile(newDir).(*Local)
	if !ok || nl == nil {
		return linux.EINVAL
	}
	oldPath := path.Join(l.path, oldName)
	newPath := path.Join(nl.path, newName)

	return renameFile(oldPath, newPath)
}

// Readlink implements tether.File.Readlink.
//
// Not properly implemented.
func (l *Local) Readlink() (string, error) {
	return os.Readlink(l.path)
}

// Renamed implements tether.File.Renamed.
//
// A notification with no error channel: a foreign parent is ignored
// (path kept) instead of crashing the server.
func (l *Local) Renamed(parent tether.File, newName string) {
	if isReservedStoreName(newName) {
		return
	}
	if pl, ok := tether.UnwrapFile(parent).(*Local); ok && pl != nil {
		l.path = path.Join(pl.path, newName)
	}
}

// SetAttr implements tether.File.SetAttr.
func (l *Local) SetAttr(valid tether.SetAttrMask, attr tether.SetAttr) error {
	// CTime cannot be set, but Linux sends it along with other fields --
	// e.g. when truncate(2) is called -- so accept and ignore it.
	supported := tether.SetAttrMask{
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

// Remove implements tether.File.Remove.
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

// UnlinkAt implements tether.File.UnlinkAt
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
