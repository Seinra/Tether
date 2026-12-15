// Copyright 2026 The gVisor Authors.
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

package tether

// S1+S2 regression tests, ported from upstream hugelgupf/p9 PR #120
// (flush ordering) and PR #121 (lock wait with flush/conn-end), adapted to
// Tether: the S2 waiter tests run against the real GlobalLockTable
// (table-first Blocked path) instead of a bare ContextLocker stub, so they
// pin the table wait integration (grant-after-unlock, cancel-on-flush,
// cancel-on-drop) with no leaked entries.

import (
	"net"
	"testing"
	"time"

	"github.com/Seinra/Tether/linux"
	"github.com/u-root/uio/ulog"
)

// heldFLFile is a File whose Lock holds each request until the test lets it
// go. Its other methods are left to the nil File and must not be called.
type heldFLFile struct {
	File

	locked  chan struct{}
	release chan struct{}
}

func (f *heldFLFile) GetAttr(AttrMask) (QID, AttrMask, Attr, error) {
	return QID{Type: TypeRegular, Path: 0xF100}, AttrMask{Mode: true}, Attr{Mode: ModeRegular | 0o644}, nil
}

func (f *heldFLFile) Lock(int, LockType, LockFlags, uint64, uint64, string) (LockStatus, error) {
	f.locked <- struct{}{}
	<-f.release
	return LockStatusOK, nil
}

func (f *heldFLFile) Close() error { return nil }

type heldFLAttacher struct{ f *heldFLFile }

func (a heldFLAttacher) Attach() (File, error) { return a.f, nil }

// tableWaitFile is a table-backed File: identity is a fixed QID Path, the
// backend grant is a no-op OK so the advisory table verdict is authoritative.
type tableWaitFile struct {
	File

	qidPath uint64
}

func (f *tableWaitFile) GetAttr(AttrMask) (QID, AttrMask, Attr, error) {
	return QID{Type: TypeRegular, Path: f.qidPath}, AttrMask{Mode: true}, Attr{Mode: ModeRegular | 0o644}, nil
}

func (f *tableWaitFile) Walk(names []string) ([]QID, File, error) {
	if len(names) != 0 {
		return nil, nil, linux.EINVAL
	}
	return nil, f, nil
}

func (f *tableWaitFile) Lock(int, LockType, LockFlags, uint64, uint64, string) (LockStatus, error) {
	return LockStatusOK, nil
}

func (f *tableWaitFile) Close() error { return nil }

type tableWaitAttacher struct{ f *tableWaitFile }

func (a tableWaitAttacher) Attach() (File, error) { return a.f, nil }

// flWire is the client's end of a connection to a server, speaking raw
// messages, as the Client never sends Tflush.
type flWire struct {
	t    *testing.T
	conn net.Conn
}

func serveFLWire(t *testing.T, a Attacher) *flWire {
	t.Helper()
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = NewServer(a).Handle(server, server)
		close(done)
	}()
	t.Cleanup(func() {
		_ = client.Close()
		<-done
	})

	w := &flWire{t: t, conn: client}
	w.send(1, &tversion{MSize: maximumLength, Version: "9P2000.L"})
	if _, m := w.recv(); m.typ() != msgRversion {
		t.Fatalf("Tversion: got = %v, want = Rversion", m)
	}
	w.send(1, &tattach{fid: 1, Auth: tauth{Authenticationfid: noFID}})
	if _, m := w.recv(); m.typ() != msgRattach {
		t.Fatalf("Tattach: got = %v, want = Rattach", m)
	}
	return w
}

func (w *flWire) send(tg tag, m message) {
	w.t.Helper()
	if err := send(ulog.Null, w.conn, tg, m); err != nil {
		w.t.Fatalf("send(%v): got = %v, want = nil", m, err)
	}
}

func (w *flWire) recv() (tag, message) {
	w.t.Helper()
	tg, m, err := recv(ulog.Null, w.conn, maximumLength, msgDotLRegistry.get)
	if err != nil {
		w.t.Fatalf("recv: got = %v, want = nil", err)
	}
	return tg, m
}

// S1: a Tflush must never be answered before the request it flushes. The
// window in which a Tflush could overtake its request is short, so try it
// often.
func TestFlushAnswersAfterTheRequestItFlushes(t *testing.T) {
	f := &heldFLFile{locked: make(chan struct{}), release: make(chan struct{})}
	w := serveFLWire(t, heldFLAttacher{f})
	defer GlobalLockTable.TryLockTest(0xF100, "", 0, Unlock, 0, 0)

	// The window in which a Tflush could overtake its request is short,
	// so try it often.
	for i := 0; i < 1000; i++ {
		w.send(2, &tlock{fid: 1, Type: WriteLock})
		w.send(3, &tflush{OldTag: 2})

		<-f.locked
		f.release <- struct{}{}

		if tg, _ := w.recv(); tg != 2 {
			t.Fatalf("try %d: got = the answer to tag %d first, want = the answer to the flushed request", i, tg)
		}
		if tg, m := w.recv(); tg != 3 || m.typ() != msgRflush {
			t.Fatalf("try %d: got = %v for tag %d, want = Rflush for tag 3", i, m, tg)
		}
	}
}

// S2: a blocking waiter on a table-held range is granted once the holder
// unlocks. A table that answers Blocked immediately (no wait) fails this:
// the waiter would report Blocked instead of OK.
func TestTableBlockedWaitGrantedAfterUnlock(t *testing.T) {
	const qidPath = 0xF1A7
	f := &tableWaitFile{qidPath: qidPath}
	w := serveFLWire(t, tableWaitAttacher{f})
	defer GlobalLockTable.TryLockTest(qidPath, "holder", 1, Unlock, 0, 0)
	defer GlobalLockTable.TryLockTest(qidPath, "waiter", 2, Unlock, 0, 0)

	w.send(10, &tlock{fid: 1, Type: WriteLock, PID: 1, Client: "holder"})
	if tg, m := w.recv(); tg != 10 || m.(*rlock).Status != LockStatusOK {
		t.Fatalf("holder lock: got = %v for tag %d, want = Rlock OK for tag 10", m, tg)
	}

	// Blocking waiter on the same range. No reply is read yet: the waiter
	// must stay pending until the holder releases.
	w.send(11, &tlock{fid: 1, Type: WriteLock, Flags: LockFlagsBlock, PID: 2, Client: "waiter"})
	w.send(12, &tlock{fid: 1, Type: Unlock, PID: 1, Client: "holder"})

	// The unlock and the granted waiter have no required order between
	// each other; collect both and check the set.
	got := map[tag]LockStatus{}
	for i := 0; i < 2; i++ {
		tg, m := w.recv()
		rl, ok := m.(*rlock)
		if !ok {
			t.Fatalf("reply %d: got = %v for tag %d, want = Rlock", i, m, tg)
		}
		got[tg] = rl.Status
	}
	if got[11] != LockStatusOK {
		t.Fatalf("waiter lock: got status = %v, want = OK (waiter was not granted after unlock)", got[11])
	}
	if got[12] != LockStatusOK {
		t.Fatalf("holder unlock: got status = %v, want = OK", got[12])
	}
	if typ, _, _, _, _, err := GlobalLockTable.GetLockTest(qidPath, "holder", 1, WriteLock, 0, 0); err != nil || typ == Unlock {
		t.Fatalf("table after grant: waiter holds, holder must conflict: got = (%v, %v), want conflict", typ, err)
	}
}

// S2: flushing a waiting blocking lock ends the wait with a truthful
// Blocked (the lock was not taken) and leaves no table entry behind.
func TestTableBlockedWaitEndsOnFlush(t *testing.T) {
	const qidPath = 0xF1B7
	f := &tableWaitFile{qidPath: qidPath}
	w := serveFLWire(t, tableWaitAttacher{f})
	defer GlobalLockTable.TryLockTest(qidPath, "holder", 1, Unlock, 0, 0)
	defer GlobalLockTable.TryLockTest(qidPath, "waiter", 2, Unlock, 0, 0)

	w.send(10, &tlock{fid: 1, Type: WriteLock, PID: 1, Client: "holder"})
	if tg, m := w.recv(); tg != 10 || m.(*rlock).Status != LockStatusOK {
		t.Fatalf("holder lock: got = %v for tag %d, want = Rlock OK for tag 10", m, tg)
	}
	before := GlobalLockTable.Count()

	w.send(11, &tlock{fid: 1, Type: WriteLock, Flags: LockFlagsBlock, PID: 2, Client: "waiter"})
	w.send(12, &tflush{OldTag: 11})

	// S1 ordering: the flushed request answers before the Rflush.
	tg, m := w.recv()
	rl, ok := m.(*rlock)
	if tg != 11 || !ok || rl.Status != LockStatusBlocked {
		t.Fatalf("waiter after flush: got = %v for tag %d, want = Rlock Blocked for tag 11", m, tg)
	}
	if tg, m := w.recv(); tg != 12 || m.typ() != msgRflush {
		t.Fatalf("flush: got = %v for tag %d, want = Rflush for tag 12", m, tg)
	}
	if n := GlobalLockTable.Count(); n != before {
		t.Fatalf("table entries: got = %d, want = %d (flushed waiter leaked an entry)", n, before)
	}
}

// S2: dropping the connection ends a waiting blocking lock (the server
// cancels the request context on conn-end) and the waiter leaves no table
// entry behind. A server that answers Blocked immediately fails the
// no-early-reply pin below.
func TestTableBlockedWaitEndsOnDrop(t *testing.T) {
	const qidPath = 0xF1C7
	if st, err := GlobalLockTable.TryLockTest(qidPath, "holder", 1, WriteLock, 0, 0); err != nil || st != LockStatusOK {
		t.Fatalf("direct holder grant: got = (%v, %v), want = (OK, nil)", st, err)
	}
	defer GlobalLockTable.TryLockTest(qidPath, "holder", 1, Unlock, 0, 0)
	defer GlobalLockTable.TryLockTest(qidPath, "waiter", 2, Unlock, 0, 0)

	f := &tableWaitFile{qidPath: qidPath}
	w := serveFLWire(t, tableWaitAttacher{f})

	w.send(11, &tlock{fid: 1, Type: WriteLock, Flags: LockFlagsBlock, PID: 2, Client: "waiter"})

	// The waiter must stay pending: any reply before the drop means the
	// table did not wait.
	if err := w.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	if _, _, err := recv(ulog.Null, w.conn, maximumLength, msgDotLRegistry.get); err == nil {
		t.Fatalf("waiter: got an early reply, want = still waiting (table did not block)")
	}
	if err := w.conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatalf("SetReadDeadline(reset): %v", err)
	}

	// Drop the connection; the cleanup in serveFLWire then waits for
	// Handle to return, which requires the waiter to have ended.
	_ = w.conn.Close()

	// The waiter was never granted: the holder still conflicts it and the
	// waiter holds nothing of its own.
	if typ, _, _, _, _, err := GlobalLockTable.GetLockTest(qidPath, "waiter", 2, WriteLock, 0, 0); err != nil || typ == Unlock {
		t.Fatalf("table after drop: waiter must still conflict holder: got = (%v, %v), want conflict", typ, err)
	}
}
