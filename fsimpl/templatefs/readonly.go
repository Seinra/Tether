package templatefs

import (
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

// NotSymlinkFile denies Readlink with EINVAL.
//
// EINVAL is returned by readlink(2) when the file is not a symlink.
type NotSymlinkFile struct{}

// Readlink implements tether.File.Readlink.
func (NotSymlinkFile) Readlink() (string, error) {
	return "", linux.EINVAL
}

// NotDirectoryFile denies any directory operations with ENOTDIR.
//
// Those operations are Create, Mkdir, Symlink, Link, Mknod, RenameAt,
// UnlinkAt, and Readdir.
type NotDirectoryFile struct{}

// Create implements tether.File.Create.
func (NotDirectoryFile) Create(name string, mode tether.OpenFlags, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.File, tether.QID, uint32, error) {
	return nil, tether.QID{}, 0, linux.ENOTDIR
}

// Mkdir implements tether.File.Mkdir.
func (NotDirectoryFile) Mkdir(name string, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOTDIR
}

// Symlink implements tether.File.Symlink.
func (NotDirectoryFile) Symlink(oldname string, newname string, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOTDIR
}

// Link implements tether.File.Link.
func (NotDirectoryFile) Link(target tether.File, newname string) error {
	return linux.ENOTDIR
}

// Mknod implements tether.File.Mknod.
func (NotDirectoryFile) Mknod(name string, mode tether.FileMode, major uint32, minor uint32, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOTDIR
}

// RenameAt implements tether.File.RenameAt.
func (NotDirectoryFile) RenameAt(oldname string, newdir tether.File, newname string) error {
	return linux.ENOTDIR
}

// UnlinkAt implements tether.File.UnlinkAt.
func (NotDirectoryFile) UnlinkAt(name string, flags uint32) error {
	return linux.ENOTDIR
}

// Readdir implements tether.File.Readdir.
func (NotDirectoryFile) Readdir(offset uint64, count uint32) (tether.Dirents, error) {
	return nil, linux.ENOTDIR
}

// ReadOnlyFile returns default denials for all methods except Open, ReadAt,
// Walk, Close, and GetAttr.
//
// Returns EROFS for most modifying operations, ENOTDIR for file creation ops
// or readdir, EINVAL for readlink, xattr and lock operations return ENOSYS.
//
// Does nothing for Renamed.
type ReadOnlyFile struct {
	NotSymlinkFile
	NotDirectoryFile
	XattrUnimplemented
	NoopRenamed
	NotLockable
}

// FSync implements tether.File.FSync.
func (ReadOnlyFile) FSync() error {
	return linux.EROFS
}

// SetAttr implements tether.File.SetAttr.
func (ReadOnlyFile) SetAttr(valid tether.SetAttrMask, attr tether.SetAttr) error {
	return linux.EROFS
}

// Remove implements tether.File.Remove.
func (ReadOnlyFile) Remove() error {
	return linux.EROFS
}

// Rename implements tether.File.Rename.
func (ReadOnlyFile) Rename(directory tether.File, name string) error {
	return linux.EROFS
}

// WriteAt implements tether.File.WriteAt.
func (ReadOnlyFile) WriteAt(p []byte, offset int64) (int, error) {
	return 0, linux.EROFS
}

// Flush implements tether.File.Flush.
func (ReadOnlyFile) Flush() error {
	return nil
}

// ReadOnlyDir implements default denials for all methods except Walk, Open,
// GetAttr, Readdir, Close.
//
// Creation operations return EROFS. Read/write operations return EISDIR.
// EINVAL for readlink. Renaming does nothing by default, xattr and locking are
// unimplemented.
type ReadOnlyDir struct {
	NotSymlinkFile
	IsDir
	XattrUnimplemented
	NoopRenamed
	NotLockable
}

// Create implements tether.File.Create.
func (ReadOnlyDir) Create(name string, mode tether.OpenFlags, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.File, tether.QID, uint32, error) {
	return nil, tether.QID{}, 0, linux.EROFS
}

// Mkdir implements tether.File.Mkdir.
func (ReadOnlyDir) Mkdir(name string, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.EROFS
}

// Symlink implements tether.File.Symlink.
func (ReadOnlyDir) Symlink(oldname string, newname string, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.EROFS
}

// Link implements tether.File.Link.
func (ReadOnlyDir) Link(target tether.File, newname string) error {
	return linux.EROFS
}

// Mknod implements tether.File.Mknod.
func (ReadOnlyDir) Mknod(name string, mode tether.FileMode, major uint32, minor uint32, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.EROFS
}

// RenameAt implements tether.File.RenameAt.
func (ReadOnlyDir) RenameAt(oldname string, newdir tether.File, newname string) error {
	return linux.EROFS
}

// UnlinkAt implements tether.File.UnlinkAt.
func (ReadOnlyDir) UnlinkAt(name string, flags uint32) error {
	return linux.EROFS
}

// Readdir implements tether.File.Readdir.
func (ReadOnlyDir) Readdir(offset uint64, count uint32) (tether.Dirents, error) {
	return nil, linux.EROFS
}

// FSync implements tether.File.FSync.
func (ReadOnlyDir) FSync() error {
	return linux.EROFS
}

// SetAttr implements tether.File.SetAttr.
func (ReadOnlyDir) SetAttr(valid tether.SetAttrMask, attr tether.SetAttr) error {
	return linux.EROFS
}

// Remove implements tether.File.Remove.
func (ReadOnlyDir) Remove() error {
	return linux.EROFS
}

// Rename implements tether.File.Rename.
func (ReadOnlyDir) Rename(directory tether.File, name string) error {
	return linux.EROFS
}

// IsDir returns EISDIR for ReadAt and WriteAt.
type IsDir struct{}

// WriteAt implements tether.File.WriteAt.
func (IsDir) WriteAt(p []byte, offset int64) (int, error) {
	return 0, linux.EISDIR
}

// ReadAt implements tether.File.ReadAt.
func (IsDir) ReadAt(p []byte, offset int64) (int, error) {
	return 0, linux.EISDIR
}
