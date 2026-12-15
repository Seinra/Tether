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

package tether_test

import (
	"net"
	"testing"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/tether"
)

var lockQID = tether.QID{Type: tether.TypeRegular, Path: 1}

// lockFile is a single-node file that does not implement LockGetter.
type lockFile struct {
	templatefs.NoopFile
}

func (f *lockFile) Walk([]string) ([]tether.QID, tether.File, error) {
	return []tether.QID{lockQID}, f, nil
}

func (f *lockFile) GetAttr(tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return lockQID, tether.AttrMask{Mode: true}, tether.Attr{Mode: tether.ModeRegular | 0o644}, nil
}

// heldLockFile implements LockGetter, reporting held as the conflicting lock
// and recording the request it was asked about.
type heldLockFile struct {
	lockFile
	held tether.LockType
	got  []any
}

func (f *heldLockFile) Walk([]string) ([]tether.QID, tether.File, error) {
	return []tether.QID{lockQID}, f, nil
}

func (f *heldLockFile) GetLock(pid int, locktype tether.LockType, start, length uint64, client string) (tether.LockType, uint64, uint64, int, string, error) {
	f.got = []any{pid, locktype, start, length, client}
	return f.held, 10, 20, 42, "holder", nil
}

type fileAttacher struct{ root tether.File }

func (a fileAttacher) Attach() (tether.File, error) { return a.root, nil }

func serveFile(t *testing.T, root tether.File) tether.File {
	t.Helper()
	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = tether.NewServer(fileAttacher{root}).Handle(srv, srv)
		close(done)
	}()
	t.Cleanup(func() {
		_ = cli.Close()
		_ = srv.Close()
		<-done
	})
	c, err := tether.NewClient(cli)
	if err != nil {
		t.Fatalf("NewClient: got = %v, want = nil", err)
	}
	f, err := c.Attach("")
	if err != nil {
		t.Fatalf("Attach: got = %v, want = nil", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestClientGetLock(t *testing.T) {
	t.Run("Conflict", func(t *testing.T) {
		root := &heldLockFile{held: tether.WriteLock}
		f := serveFile(t, root)
		typ, start, length, pid, client, err := f.(tether.LockGetter).GetLock(7, tether.ReadLock, 100, 5, "vm")
		if err != nil {
			t.Fatalf("GetLock: got = %v, want = nil", err)
		}
		if typ != tether.WriteLock || start != 10 || length != 20 || pid != 42 || client != "holder" {
			t.Errorf("GetLock: got = %v %d %d %d %q, want = WriteLock 10 20 42 \"holder\"", typ, start, length, pid, client)
		}
		want := []any{7, tether.ReadLock, uint64(100), uint64(5), "vm"}
		for i := range want {
			if root.got[i] != want[i] {
				t.Errorf("server saw %v, want %v", root.got, want)
				break
			}
		}
	})

	t.Run("Unimplemented", func(t *testing.T) {
		f := serveFile(t, &lockFile{})
		typ, start, length, pid, _, err := f.(tether.LockGetter).GetLock(7, tether.WriteLock, 100, 5, "vm")
		if err != nil {
			t.Fatalf("GetLock: got = %v, want = nil", err)
		}
		if typ != tether.Unlock || start != 100 || length != 5 || pid != 7 {
			t.Errorf("GetLock: got = %v %d %d %d, want = Unlock 100 5 7", typ, start, length, pid)
		}
	})
}
