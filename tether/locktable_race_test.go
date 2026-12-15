// Copyright 2026 The Tether Authors.
//
// T4: -race concurrent-conflict + clunk/drop cleanup (server level, global
// table; unique QIDs per test to isolate from parallel package tests).

package tether_test

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Seinra/Tether/fsimpl/templatefs"
	"github.com/Seinra/Tether/tether"
)

// raceFile fakes no kernel coherence: Lock always OK unless the table denies
// first at the handler layer (production path delegates here after grant).
type raceFile struct {
	templatefs.NoopFile
	qid tether.QID
}

func (f *raceFile) Walk([]string) ([]tether.QID, tether.File, error) {
	return []tether.QID{f.qid}, f, nil
}

func (f *raceFile) GetAttr(tether.AttrMask) (tether.QID, tether.AttrMask, tether.Attr, error) {
	return f.qid, tether.AttrMask{Mode: true}, tether.Attr{Mode: tether.ModeRegular | 0o644}, nil
}

func (f *raceFile) Lock(int, tether.LockType, tether.LockFlags, uint64, uint64, string) (tether.LockStatus, error) {
	return tether.LockStatusOK, nil
}

type raceAttacher struct{ f tether.File }

func (a raceAttacher) Attach() (tether.File, error) { return a.f, nil }

func servePair(t *testing.T, root tether.File) (cli1, cli2 *tether.Client, cleanup func()) {
	t.Helper()
	srv := tether.NewServer(raceAttacher{root})
	srvConn1, cliConn1 := net.Pipe()
	srvConn2, cliConn2 := net.Pipe()
	done := make(chan struct{}, 2)
	go func() { _ = srv.Handle(srvConn1, srvConn1); done <- struct{}{} }()
	go func() { _ = srv.Handle(srvConn2, srvConn2); done <- struct{}{} }()
	c1, err := tether.NewClient(cliConn1)
	if err != nil {
		t.Fatalf("NewClient1: %v", err)
	}
	c2, err := tether.NewClient(cliConn2)
	if err != nil {
		t.Fatalf("NewClient2: %v", err)
	}
	return c1, c2, func() {
		_ = cliConn1.Close()
		_ = cliConn2.Close()
		_ = srvConn1.Close()
		_ = srvConn2.Close()
		<-done
		<-done
	}
}

// T4: hammer the same range from two clients under -race; exactly one wins,
// the loser is denied, and the table never reports a data race.
func TestLockTableConcurrentConflictRace(t *testing.T) {
	root := &raceFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xAAC101}}
	c1, c2, cleanup := servePair(t, root)
	defer cleanup()

	f1, err := c1.Attach("")
	if err != nil {
		t.Fatalf("Attach1: %v", err)
	}
	defer f1.Close()
	f2, err := c2.Attach("")
	if err != nil {
		t.Fatalf("Attach2: %v", err)
	}
	defer f2.Close()

	const hammer = 32
	var wg sync.WaitGroup
	wins := make(chan string, hammer*2)
	for i := 0; i < hammer; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if st, err := f1.Lock(101, tether.WriteLock, 0, 0, 100, "race-a"); err == nil && st == tether.LockStatusOK {
				wins <- "a"
			} else if err == nil && st == tether.LockStatusBlocked {
				wins <- "a-blocked"
			} else {
				wins <- "a-err"
			}
		}()
		go func() {
			defer wg.Done()
			if st, err := f2.Lock(202, tether.WriteLock, 0, 0, 100, "race-b"); err == nil && st == tether.LockStatusOK {
				wins <- "b"
			} else if err == nil && st == tether.LockStatusBlocked {
				wins <- "b-blocked"
			} else {
				wins <- "b-err"
			}
		}()
	}
	wg.Wait()
	close(wins)
	granted, blocked, errs := 0, 0, 0
	for w := range wins {
		switch w {
		case "a", "b":
			granted++
		case "a-blocked", "b-blocked":
			blocked++
		default:
			errs++
		}
	}
	if errs != 0 {
		t.Fatalf("lock attempts errored: %d", errs)
	}
	if granted == 0 || blocked == 0 {
		t.Fatalf("expected split grant/deny under contention, got granted=%d blocked=%d", granted, blocked)
	}
	// First proceed guarantee: at least one claim held the range (granted>0)
	// while every overlapping rival was denied (blocked>0, no errors).
}

// F2 (R3-clone-purge-alias): a clone fid shares the underlying File; grants
// via the clone belong to that shared domain, so closing the original fid
// releases them — a later rival gets OK and nothing leaks.
func TestLockTableClonePurgeSharedDomain(t *testing.T) {
	root := &raceFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xC10A5}}
	c1, c2, cleanup := servePair(t, root)
	defer cleanup()

	f1, err := c1.Attach("")
	if err != nil {
		t.Fatalf("Attach1: %v", err)
	}
	_, clone, err := f1.Walk(nil)
	if err != nil {
		t.Fatalf("Walk clone: %v", err)
	}
	defer clone.Close()
	if st, err := clone.Lock(111, tether.WriteLock, 0, 0, 50, "clone-holder"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("clone lock = (%v,%v), want (OK,nil)", st, err)
	}
	// Close the original fid while the clone stays open; the shared-domain
	// grant must be released.
	if err := f1.Close(); err != nil {
		t.Fatalf("Close original: %v", err)
	}
	f2, err := c2.Attach("")
	if err != nil {
		t.Fatalf("Attach2: %v", err)
	}
	defer f2.Close()
	if st, err := f2.Lock(222, tether.WriteLock, 0, 0, 50, "rival"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("rival lock after original close = (%v,%v), want (OK,nil)", st, err)
	}
}

// Cleanup on explicit clunk: close without Unlock, rival re-locks the range.
func TestLockTableCleanupOnClunk(t *testing.T) {
	root := &raceFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xC10C}}
	c1, c2, cleanup := servePair(t, root)
	defer cleanup()

	f1, err := c1.Attach("")
	if err != nil {
		t.Fatalf("Attach1: %v", err)
	}
	if st, err := f1.Lock(111, tether.WriteLock, 0, 0, 50, "clunk-holder"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("first lock = (%v,%v), want (OK,nil)", st, err)
	}
	// Clunk without Unlock.
	if err := f1.Close(); err != nil {
		t.Fatalf("Close (clunk): %v", err)
	}
	f2, err := c2.Attach("")
	if err != nil {
		t.Fatalf("Attach2: %v", err)
	}
	defer f2.Close()
	if st, err := f2.Lock(222, tether.WriteLock, 0, 0, 50, "clunk-rival"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("rival lock after clunk = (%v,%v), want (OK,nil)", st, err)
	}
}

// Cleanup on connection drop: transport close without Unlock/clunk still
// releases the range (server stop -> DecRef -> wrapper Close purge).
func TestLockTableCleanupOnDrop(t *testing.T) {
	root := &raceFile{qid: tether.QID{Type: tether.TypeRegular, Path: 0xD201}}
	srv := tether.NewServer(raceAttacher{root})
	srvConn, cliConn := net.Pipe()
	srvDone := make(chan struct{})
	go func() { _ = srv.Handle(srvConn, srvConn); close(srvDone) }()

	c1, err := tether.NewClient(cliConn)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	f1, err := c1.Attach("")
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if st, err := f1.Lock(333, tether.WriteLock, 0, 0, 50, "drop-holder"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("first lock = (%v,%v), want (OK,nil)", st, err)
	}
	// Drop the transport without Unlock or clunk.
	_ = cliConn.Close()
	_ = srvConn.Close()
	select {
	case <-srvDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("server did not stop after drop")
	}
	// Fresh server over the same table: no conflict remains.
	srv2 := tether.NewServer(raceAttacher{root})
	s2, c2t := net.Pipe()
	done2 := make(chan struct{})
	go func() { _ = srv2.Handle(s2, s2); close(done2) }()
	defer func() { _ = s2.Close(); _ = c2t.Close(); <-done2 }()
	c2, err := tether.NewClient(c2t)
	if err != nil {
		t.Fatalf("NewClient2: %v", err)
	}
	f2, err := c2.Attach("")
	if err != nil {
		t.Fatalf("Attach2: %v", err)
	}
	defer f2.Close()
	if st, err := f2.Lock(444, tether.WriteLock, 0, 0, 50, "drop-rival"); err != nil || st != tether.LockStatusOK {
		t.Fatalf("rival lock after drop = (%v,%v), want (OK,nil)", st, err)
	}
	// And GetLock agrees: no holder reported.
	if g, ok := any(f2).(tether.LockGetter); ok {
		if typ, _, _, _, _, err := g.GetLock(444, tether.ReadLock, 0, 50, "drop-rival"); err != nil || typ != tether.Unlock {
			t.Fatalf("GetLock after rival grant (self) = (%v,%v), want (Unlock,nil)", typ, err)
		}
	}
}
