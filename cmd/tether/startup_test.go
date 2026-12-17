package main

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStartupComposition pins RH-R3-003: the observable startup
// contract of main() with the REAL built binary — fail-closed exits
// before bind (exit 1, exact stderr), and the serving announcement
// carrying the resolved absolute root after a successful bind.
// Characterization of shipped behavior (slices A+B); the empty-root
// subcase additionally pins the RH-R3-001 fix end to end.
func TestStartupComposition(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	binName := "tether-under-test"
	if filepath.Ext(os.Args[0]) == ".exe" {
		binName += ".exe"
	}
	bin := filepath.Join(t.TempDir(), binName)
	build := exec.Command(goBin, "build", "-o", bin, "./cmd/tether")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/tether: %v\n%s", err, out)
	}

	runFail := func(t *testing.T, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%v: err = %v (%T), want exit status 1", args, err, err)
		}
		if exitErr.ExitCode() != 1 {
			t.Fatalf("%v: exit = %d, want 1 (stderr %q)", args, exitErr.ExitCode(), stderr.String())
		}
		return stderr.String()
	}

	t.Run("vsock without root fails closed", func(t *testing.T) {
		stderr := runFail(t, "-vsock", "46759")
		if !strings.Contains(stderr, "-root is required in vsock mode") {
			t.Fatalf("stderr = %q, want -root required message", stderr)
		}
	})

	t.Run("tcp missing root fails before bind", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "nope-root-xyz")
		stderr := runFail(t, "-root", missing, "127.0.0.1:39997")
		if !strings.Contains(stderr, "err: tether: -root") || !strings.Contains(stderr, "nope-root-xyz") {
			t.Fatalf("stderr = %q, want err naming the missing root", stderr)
		}
	})

	t.Run("explicit empty root fails closed", func(t *testing.T) {
		stderr := runFail(t, "-root", "", "127.0.0.1:39997")
		if !strings.Contains(stderr, "empty") {
			t.Fatalf("stderr = %q, want empty-value failure", stderr)
		}
	})

	t.Run("vsock explicit empty root fails closed", func(t *testing.T) {
		stderr := runFail(t, "-vsock", "46759", "-root", "")
		if !strings.Contains(stderr, "empty") {
			t.Fatalf("stderr = %q, want empty-value failure (explicit empty must not pass as set)", stderr)
		}
	})

	t.Run("announces resolved root after bind", func(t *testing.T) {
		root := t.TempDir()
		cmd := exec.Command(bin, "-root", root, "127.0.0.1:0")
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			t.Fatalf("stderr pipe: %v", err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("start server: %v", err)
		}
		defer func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		lineCh := make(chan string, 1)
		go func() {
			line, _ := bufio.NewReader(stderrPipe).ReadString('\n')
			lineCh <- line
		}()
		absRoot, _ := filepath.Abs(root)
		want := "tether: serving root " + absRoot + " on tcp 127.0.0.1:0"
		select {
		case line := <-lineCh:
			if !strings.Contains(line, want) {
				t.Fatalf("first stderr line = %q, want announcement %q", line, want)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for serving announcement")
		}
	})
}
