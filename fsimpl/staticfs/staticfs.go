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

// Package staticfs implements a read-only in-memory file system.
package staticfs

import (
	"fmt"
	"strings"

	"github.com/Seinra/Tether/fsimpl/qids"
	"github.com/Seinra/Tether/fsimpl/readdir"
	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
	"golang.org/x/exp/maps"
	"golang.org/x/exp/slices"
)

// Option is a configurator for New.
type Option func(*attacher) error

// WithFile includes the file named name with file contents content in the file system.
func WithFile(name, content string) Option {
	return func(a *attacher) error {
		if strings.Contains(name, "/") {
			return fmt.Errorf("directories are not supported by staticfs")
		}
		if _, ok := a.files[name]; ok {
			return fmt.Errorf("file named %q already exists", name)
		}

		f := qids.NewWrapperFile(ReadOnlyFile(content), qids.NewMapper(a.paths))
		a.files[name] = f

		// Precompute QID for Readdir.
		qid, _, _, err := f.GetAttr(tether.AttrMask{Mode: true})
		if err != nil {
			return err
		}
		a.qids[name] = qid
		return nil
	}
}

// New creates a new read-only static file system defined by the files passed
// with opts.
//
// staticfs only supports one directory with regular files.
func New(opts ...Option) (tether.Attacher, error) {
	a := &attacher{
		files: make(map[string]tether.File),
		qids:  make(map[string]tether.QID),
		paths: &qids.PathGenerator{},
	}
	for _, o := range opts {
		if err := o(a); err != nil {
			return nil, err
		}
	}
	return a, nil
}

type attacher struct {
	// files maps filenames to file contents.
	files map[string]tether.File
	qids  map[string]tether.QID

	paths *qids.PathGenerator
}

// Attach implements tether.Attacher.Attach.
func (a *attacher) Attach() (tether.File, error) {
	return &dir{a: a}, nil
}

type statfs struct{}

// StatFS implements tether.File.StatFS.
func (statfs) StatFS() (tether.FSStat, error) {
	return tether.FSStat{
		Type:      0x01021997, /* V9FS_MAGIC */
		BlockSize: 4096,       /* whatever */
	}, nil
}

// dir is the root directory.
type dir struct {
	statfs
	tether.DefaultWalkGetAttr
	templatefs.ReadOnlyDir
	templatefs.NilCloser

	a *attacher
}

var (
	// PathGenerator leaves Path: 0 unused.
	rootQID = tether.QID{Type: tether.TypeDir, Path: 0, Version: 0}
)

var _ tether.File = &dir{}

// Open implements tether.File.Open.
func (d *dir) Open(mode tether.OpenFlags) (tether.QID, uint32, error) {
	if mode.Mode() == tether.ReadOnly {
		return rootQID, 4096, nil
	}
	return tether.QID{}, 0, linux.EROFS
}

// Walk implements tether.File.Walk.
func (d *dir) Walk(names []string) ([]tether.QID, tether.File, error) {
	switch len(names) {
	case 0:
		return nil, d, nil

	case 1:
		file, ok := d.a.files[names[0]]
		if !ok {
			return nil, nil, linux.ENOENT
		}
		return []tether.QID{d.a.qids[names[0]]}, file, nil

	default:
		return nil, nil, linux.ENOENT
	}
}

// GetAttr implements tether.File.GetAttr.
func (d *dir) GetAttr(req tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return rootQID, req, tether.Attr{
		Mode:  tether.ModeDirectory | 0666,
		UID:   0,
		GID:   0,
		NLink: 2,
	}, nil
}

// Readdir implements tether.File.Readdir.
func (d *dir) Readdir(offset uint64, count uint32) (tether.Dirents, error) {
	names := maps.Keys(d.a.files)
	slices.Sort(names)
	return readdir.Readdir(offset, count, names, d.a.qids)
}

// ReadOnlyFile returns a read-only tether.File using a QID with path 0.
func ReadOnlyFile(content string) tether.File {
	return &file{
		Reader: strings.NewReader(content),
		qid: tether.QID{
			Type:    tether.TypeRegular,
			Version: 0,
			Path:    0,
		},
	}
}

// file is a read-only file.
type file struct {
	statfs
	tether.DefaultWalkGetAttr
	templatefs.ReadOnlyFile
	templatefs.NilCloser

	*strings.Reader

	qid tether.QID
}

var _ tether.File = &file{}

// Walk implements tether.File.Walk.
func (f *file) Walk(names []string) ([]tether.QID, tether.File, error) {
	if len(names) == 0 {
		return nil, f, nil
	}
	return nil, nil, linux.ENOTDIR
}

// Open implements tether.File.Open.
func (f *file) Open(mode tether.OpenFlags) (tether.QID, uint32, error) {
	if mode.Mode() == tether.ReadOnly {
		return f.qid, 4096, nil
	}
	return tether.QID{}, 0, linux.EROFS
}

// GetAttr implements tether.File.GetAttr.
func (f *file) GetAttr(req tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return f.qid, req, tether.Attr{
		Mode:      tether.ModeRegular | 0666,
		UID:       0,
		GID:       0,
		NLink:     0,
		Size:      uint64(f.Reader.Size()),
		BlockSize: 4096, /* whatever? */
	}, nil
}
