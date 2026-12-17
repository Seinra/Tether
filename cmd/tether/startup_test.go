package main

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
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

	t.Run("vsock with address arg fails closed", func(t *testing.T) {
		stderr := runFail(t, "-vsock", "46759", "127.0.0.1:3333")
		if !strings.Contains(stderr, "-vsock takes no address argument") {
			t.Fatalf("stderr = %q, want no-address-arg message", stderr)
		}
	})

	t.Run("unix and vsock are mutually exclusive", func(t *testing.T) {
		stderr := runFail(t, "-unix", "-vsock", "46759", "-root", ".")
		if !strings.Contains(stderr, "mutually exclusive") {
			t.Fatalf("stderr = %q, want mutual-exclusion message", stderr)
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

	// Verifier F1 (RH-R3-003 discrimination): with a RELATIVE -root
	// flag, the announcement must carry the resolved absolute root,
	// not the raw flag value — an absolute-path input cannot
	// discriminate the two (the shipped subcase above cannot either).
	t.Run("announces resolved root for relative flag", func(t *testing.T) {
		parent := t.TempDir()
		if err := os.Mkdir(filepath.Join(parent, "relshare"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "-root", "relshare", "127.0.0.1:0")
		cmd.Dir = parent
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
		want := "tether: serving root " + filepath.Join(parent, "relshare") + " on tcp 127.0.0.1:0"
		select {
		case line := <-lineCh:
			if !strings.Contains(line, want) {
				t.Fatalf("first stderr line = %q, want resolved announcement %q", line, want)
			}
			if strings.Contains(line, "serving root relshare on") {
				t.Fatalf("announcement carries raw relative flag, want resolved absolute: %q", line)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for serving announcement")
		}
	})

	// Verifier F1 (announce-after-bind discrimination): a bind
	// failure must exit 2 with NO serving announcement.
	t.Run("bind failure announces nothing", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = listener.Close() }()
		port := listener.Addr().(*net.TCPAddr).Port
		cmd := exec.Command(bin, "-root", t.TempDir(), fmt.Sprintf("127.0.0.1:%d", port))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		exitErr, ok := runErr.(*exec.ExitError)
		if !ok || exitErr.ExitCode() != 2 {
			t.Fatalf("err = %v, want exit status 2 (stderr %q)", runErr, stderr.String())
		}
		if !strings.Contains(stderr.String(), "err binding") {
			t.Fatalf("stderr = %q, want bind failure", stderr.String())
		}
		if strings.Contains(stderr.String(), "serving root") {
			t.Fatalf("stderr = %q, must not announce serving on bind failure", stderr.String())
		}
	})
}
