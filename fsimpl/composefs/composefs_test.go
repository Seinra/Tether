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

package composefs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/fsimpl/staticfs"
	"github.com/Seinra/Tether/fsimpl/test"
	"github.com/Seinra/Tether/tether"
)

func TestFilesMatch(t *testing.T) {
	localfsTmp := t.TempDir()
	setUmask()
	// Windows permissions are always represented as 0666 when writable.
	if err := os.WriteFile(filepath.Join(localfsTmp, "somefile"), []byte("hahaha"), 0666); err != nil {
		t.Fatal(err)
	}

	attacher, err := New(
		WithFile("foo.txt", staticfs.ReadOnlyFile("barbarbar")),
		WithFile("baz.txt", staticfs.ReadOnlyFile("barbarbarbar")),
		WithMount("localfs", localfs.Attacher(localfsTmp)),
	)
	if err != nil {
		t.Fatal(err)
	}

	test.TestReadOnlyFS(t, attacher,
		test.WithDir("", "foo.txt", "baz.txt", "localfs"),
		test.WithDir("localfs", "somefile"),
		test.WithFile("foo.txt", "barbarbar", tether.Attr{
			Mode:      tether.ModeRegular | 0666,
			Size:      9,
			BlockSize: 4096,
		}, tether.AttrMaskAll),
		test.WithFile("baz.txt", "barbarbarbar", tether.Attr{
			Mode:      tether.ModeRegular | 0666,
			Size:      12,
			BlockSize: 4096,
		}, tether.AttrMaskAll),
		test.WithFile("localfs/somefile", "hahaha", tether.Attr{
			Mode: tether.ModeRegular | localfsPerm(),
			Size: 6,
		}, tether.AttrMask{Mode: true, Size: true}),
	)
}

// localfsPerm is the mode localfs reports for a writable regular file.
//
// Windows has no execute bit, so internal.modeFromOS reports regular files
// with the execute bits set, the way Go already does for directories. The
// staticfs files above are unaffected: they synthesise their own modes rather
// than reading one off the host.
func localfsPerm() tether.FileMode {
	if runtime.GOOS == "windows" {
		return 0777
	}
	return 0666
}
