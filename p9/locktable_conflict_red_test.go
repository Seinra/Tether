// Copyright 2026 The Tether Authors.
// Table-first POSIX advisory lock coherence: pure table matrix + server
// conflict (T1 RED). Fails against today's no-coherence behavior.

package p9_test

import (
	"net"
	"testing"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/p9"
)

// coherenceFile fakes a backend with NO kernel coherence: Lock always OK.
type coherenceFile struct {
	templatefs.NoopFile
	qid p9.QID
}

func (f *coherenceFile) Walk([]string) ([]p9.QID, p9.File, error) {
	return []p9.QID{f.qid}, f, nil
}

func (f *coherenceFile) GetAttr(p9.AttrMask) (p9.QID, p9.AttrMask, p9.Attr, error) {
	return f.qid, p9.AttrMask{Mode: true}, p9.Attr{Mode: p9.ModeRegular | 0o644}, nil
}

func (f *coherenceFile) Lock(int, p9.LockType, p9.LockFlags, uint64, uint64, string) (p9.LockStatus, error) {
	return p9.LockStatusOK, nil
}

type coherenceAttacher struct{ f p9.File }

func (a coherenceAttacher) Attach() (p9.File, error) { return a.f, nil }

// T1 RED: two clients, same file, overlapping write locks — second denied.
func TestLockTableServerConflictRED(t *testing.T) {
	root := &coherenceFile{qid: p9.QID{Type: p9.TypeRegular, Path: 0xC0FFEE}}
	srv, cliA := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = p9.NewServer(coherenceAttacher{root}).Handle(srv, srv)
		close(done)
	}()
	defer func() {
		_ = cliA.Close()
		<-done
	}()

	clientA, err := p9.NewClient(cliA)
	if err != nil {
		t.Fatalf("NewClient A: %v", err)
	}
	fileA, err := clientA.Attach("")
	if err != nil {
		t.Fatalf("Attach A: %v", err)
	}
	defer fileA.Close()

	status, err := fileA.Lock(100, p9.WriteLock, 0, 10, 20, "client-a")
	if err != nil || status != p9.LockStatusOK {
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

	statusB, errB := fileB.Lock(200, p9.WriteLock, 0, 15, 10, "client-b")
	if errB == nil && statusB == p9.LockStatusOK {
		t.Fatalf("RED: conflicting second lock granted (status=%v, err=%v); table must deny", statusB, errB)
	}
}
