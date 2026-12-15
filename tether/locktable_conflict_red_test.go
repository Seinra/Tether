// Copyright 2026 The Tether Authors.
// Table-first POSIX advisory lock coherence: pure table matrix + server
// conflict (T1 RED). Fails against today's no-coherence behavior.

package tether_test

import (
	"net"
	"testing"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

// coherenceFile fakes a backend with NO kernel coherence: Lock always OK.
type coherenceFile struct {
	templatefs.NoopFile
	qid tether.QID
}

func (f *coherenceFile) Walk([]string) ([]tether.QID, tether.File, error) {
	return []tether.QID{f.qid}, f, nil
}

func (f *coherenceFile) GetAttr(tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return f.qid, tether.AttrMask{Mode: true}, tether.Attr{Mode: tether.ModeRegular | 0o644}, nil
}

func (f *coherenceFile) Lock(int, tether.LockType, tether.LockFlags, uint64, uint64, string) (tether.LockStatus, error) {
	return tether.LockStatusOK, nil
}

type coherenceAttacher struct{ f tether.File }

func (a coherenceAttacher) Attach() (tether.File, error) { return a.f, nil }

// T1 RED: two clients, same file, overlapping write locks — second denied.
func TestLockTableServerConflictRED(t *testing.T) {
	root := &coherenceFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xC0FFEE}}
	srv, cliA := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = tether.NewServer(coherenceAttacher{root}).Handle(srv, srv)
		close(done)
	}()
	defer func() {
		_ = cliA.Close()
		<-done
	}()

	clientA, err := tether.NewClient(cliA)
	if err != nil {
		t.Fatalf("NewClient A: %v", err)
	}
	fileA, err := clientA.Attach("")
	if err != nil {
		t.Fatalf("Attach A: %v", err)
	}
	defer fileA.Close()

	status, err := fileA.Lock(100, tether.WriteLock, 0, 10, 20, "client-a")
	if err != nil || status != tether.LockStatusOK {
		t.Fatalf("first lock: got %v, %v; want OK, nil", status, err)
	}

	// Second client over a second transport to the same server would need a
	// listener; instead open a second fid on the same connection with a
	// different owner identity — table must still deny overlap.
	_, fileB, err := fileA.Walk(nil)
	if err != nil {
		t.Fatalf("Walk B: %v", err)
	}
	defer fileB.Close()

	statusB, errB := fileB.Lock(200, tether.WriteLock, 0, 15, 10, "client-b")
	if errB == nil && statusB == tether.LockStatusOK {
		t.Fatalf("RED: conflicting second lock granted (status=%v, err=%v); table must deny", statusB, errB)
	}
}

// denyFile fails the next Lock call (backend denial) to exercise the
// table-first rollback path at the handler layer.
type denyFile struct {
	templatefs.NoopFile
	qid      tether.QID
	failNext bool
}

func (f *denyFile) Walk([]string) ([]tether.QID, tether.File, error) {
	return []tether.QID{f.qid}, f, nil
}

func (f *denyFile) GetAttr(tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return f.qid, tether.AttrMask{Mode: true}, tether.Attr{Mode: tether.ModeRegular | 0o644}, nil
}

func (f *denyFile) Lock(int, tether.LockType, tether.LockFlags, uint64, uint64, string) (tether.LockStatus, error) {
	if f.failNext {
		f.failNext = false
		return tether.LockStatusError, linux.EIO
	}
	return tether.LockStatusOK, nil
}

// F1 (R3-rollback-overunlock): a failed covered Read adds nothing, so the
// handler must not roll back; the pre-existing covering Write stays intact
// and a later overlapping rival stays Blocked.
func TestLockTableIdempotentCoverSurvivesBackendError(t *testing.T) {
	root := &denyFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xF1C0}}
	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = tether.NewServer(coherenceAttacher{root}).Handle(srv, srv)
		close(done)
	}()
	defer func() {
		_ = cli.Close()
		<-done
	}()

	client, err := tether.NewClient(cli)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	file, err := client.Attach("")
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer file.Close()

	if st, err := file.Lock(100, tether.WriteLock, 0, 10, 20, "owner"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("covering Write: got (%v,%v), want (OK,nil)", st, err)
	}
	// Covered Read is idempotent (adds nothing); the backend denies it.
	root.failNext = true
	if _, err := file.Lock(100, tether.ReadLock, 0, 15, 5, "owner"); err == nil {
		t.Fatalf("covered Read vs denying backend: got nil error, want backend failure")
	}
	// Covering Write must be intact: overlapping rival stays Blocked.
	_, rival, err := file.Walk(nil)
	if err != nil {
		t.Fatalf("Walk rival: %v", err)
	}
	defer rival.Close()
	if st, err := rival.Lock(200, tether.WriteLock, 0, 15, 5, "rival"); err != nil || st != tether.LockStatusBlocked {
		t.Fatalf("rival after failed cover: got (%v,%v), want (Blocked,nil)", st, err)
	}
}
