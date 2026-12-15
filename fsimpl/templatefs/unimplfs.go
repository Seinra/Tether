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

// Package templatefs provides template tether.Files.
//
// NoopFile can be used to leave some methods unimplemented in incomplete
// tether.File implementations.
//
// NilCloser, ReadOnlyFile, NotDirectoryFile, and NotSymlinkFile can be used as
// templates for commonly implemented file types. They are careful not to
// conflict with each others' methods, so they can be embedded together.
package templatefs

import (
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

// NilCloser returns nil for Close.
type NilCloser struct{}

// Close implements tether.File.Close.
func (NilCloser) Close() error {
	return nil
}

// NilSyncer returns nil for FSync.
type NilSyncer struct{}

// FSync implements tether.File.FSync.
func (NilSyncer) FSync() error {
	return nil
}

// NoopRenamed does nothing when the file is renamed.
type NoopRenamed struct{}

// Renamed implements tether.File.Renamed.
func (NoopRenamed) Renamed(parent tether.File, newName string) {}

// NotImplementedFile is a tether.File that returns ENOSYS for every listed method.
//
// Compatible with NoopRenamed, NilCloser, and NilSyncer.
type NotImplementedFile struct {
	tether.DefaultWalkGetAttr
	NotLockable
	XattrUnimplemented
}

// NoopFile is a tether.File with every method unimplemented.
type NoopFile struct {
	NotImplementedFile
	NilCloser
	NilSyncer
	NoopRenamed
}

var (
	_ tether.File = &NoopFile{}
)

// Walk implements tether.File.Walk.
func (NotImplementedFile) Walk(names []string) ([]tether.QID, tether.File, error) {
	return nil, nil, linux.ENOSYS
}

// StatFS implements tether.File.StatFS.
//
// Not implemented.
func (NotImplementedFile) StatFS() (tether.FSStat, error) {
	return tether.FSStat{}, linux.ENOSYS
}

// Open implements tether.File.Open.
func (NotImplementedFile) Open(mode tether.OpenFlags) (tether.QID, uint32, error) {
	return tether.QID{}, 0, linux.ENOSYS
}

// ReadAt implements tether.File.ReadAt.
func (NotImplementedFile) ReadAt(p []byte, offset int64) (int, error) {
	return 0, linux.ENOSYS
}

// GetAttr implements tether.File.GetAttr.
func (NotImplementedFile) GetAttr(req tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return tether.QID{}, tether.AttrMask{}, tether.Attr{}, linux.ENOSYS
}

// SetAttr implements tether.File.SetAttr.
func (NotImplementedFile) SetAttr(valid tether.SetAttrMask, attr tether.SetAttr) error {
	return linux.ENOSYS
}

// Remove implements tether.File.Remove.
func (NotImplementedFile) Remove() error {
	return linux.ENOSYS
}

// Rename implements tether.File.Rename.
func (NotImplementedFile) Rename(directory tether.File, name string) error {
	return linux.ENOSYS
}

// WriteAt implements tether.File.WriteAt.
func (NotImplementedFile) WriteAt(p []byte, offset int64) (int, error) {
	return 0, linux.ENOSYS
}

// Create implements tether.File.Create.
func (NotImplementedFile) Create(name string, mode tether.OpenFlags, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.File, tether.QID, uint32, error) {
	return nil, tether.QID{}, 0, linux.ENOSYS
}

// Mkdir implements tether.File.Mkdir.
func (NotImplementedFile) Mkdir(name string, permissions tether.FileMode, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOSYS
}

// Symlink implements tether.File.Symlink.
func (NotImplementedFile) Symlink(oldname string, newname string, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOSYS
}

// Link implements tether.File.Link.
func (NotImplementedFile) Link(target tether.File, newname string) error {
	return linux.ENOSYS
}

// Mknod implements tether.File.Mknod.
func (NotImplementedFile) Mknod(name string, mode tether.FileMode, major uint32, minor uint32, _ tether.UID, _ tether.GID) (tether.QID, error) {
	return tether.QID{}, linux.ENOSYS
}

// RenameAt implements tether.File.RenameAt.
func (NotImplementedFile) RenameAt(oldname string, newdir tether.File, newname string) error {
	return linux.ENOSYS
}

// UnlinkAt implements tether.File.UnlinkAt.
func (NotImplementedFile) UnlinkAt(name string, flags uint32) error {
	return linux.ENOSYS
}

// Readdir implements tether.File.Readdir.
func (NotImplementedFile) Readdir(offset uint64, count uint32) (tether.Dirents, error) {
	return nil, linux.ENOSYS
}

// Readlink implements tether.File.Readlink.
func (NotImplementedFile) Readlink() (string, error) {
	return "", linux.ENOSYS
}

// XattrUnimplemented implements Xattr methods returning ENOSYS.
type XattrUnimplemented struct{}

// SetXattr implements tether.File.SetXattr.
func (XattrUnimplemented) SetXattr(attr string, data []byte, flags tether.XattrFlags) error {
	return linux.ENOSYS
}

// GetXattr implements tether.File.GetXattr.
func (XattrUnimplemented) GetXattr(attr string) ([]byte, error) {
	return nil, linux.ENOSYS
}

// ListXattrs implements tether.File.ListXattrs.
func (XattrUnimplemented) ListXattrs() ([]string, error) {
	return nil, linux.ENOSYS
}

// RemoveXattr implements tether.File.RemoveXattr.
func (XattrUnimplemented) RemoveXattr(attr string) error {
	return linux.ENOSYS
}

type NotLockable struct{}

// Lock implements tether.File.Lock.
func (NotLockable) Lock(pid int, locktype tether.LockType, flags tether.LockFlags, start, length uint64, client string) (tether.LockStatus, error) {
	return tether.LockStatusOK, linux.ENOSYS
}
