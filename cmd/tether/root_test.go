package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRootExistingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "share")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	got, err := resolveRoot(dir)
	if err != nil {
		t.Fatalf("resolveRoot(%q): unexpected err %v", dir, err)
	}
	want, absErr := filepath.Abs(dir)
	if absErr != nil {
		t.Fatalf("filepath.Abs(%q): %v", dir, absErr)
	}
	if got != want {
		t.Errorf("resolveRoot(%q) = %q, want absolute %q", dir, got, want)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("resolveRoot(%q) = %q, want absolute path", dir, got)
	}
}

func TestResolveRootMissingDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	_, err := resolveRoot(missing)
	if err == nil {
		t.Fatalf("resolveRoot(%q): err = nil, want failure for missing root", missing)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("resolveRoot(%q) err = %v, want errors.Is os.ErrNotExist", missing, err)
	}
}

func TestResolveRootFileNotDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	_, err := resolveRoot(file)
	if err == nil {
		t.Fatalf("resolveRoot(%q): err = nil, want failure for file root", file)
	}
	if !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("resolveRoot(%q) err = %v, want 'not a directory'", file, err)
	}
}

func TestCheckRootRequirement(t *testing.T) {
	for name, tc := range map[string]struct {
		network string
		rootSet bool
		wantErr string
	}{
		"vsock without explicit root": {"vsock", false, "-root"},
		"vsock with explicit root":    {"vsock", true, ""},
		"tcp without explicit root":   {"tcp", false, ""},
		"unix without explicit root":  {"unix", false, ""},
	} {
		name, tc := name, tc
		t.Run(name, func(t *testing.T) {
			err := checkRootRequirement(tc.network, tc.rootSet)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("checkRootRequirement(%q, %v) = %v, want nil", tc.network, tc.rootSet, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("checkRootRequirement(%q, %v) = nil, want error mentioning -root required", tc.network, tc.rootSet)
			}
			if !strings.Contains(err.Error(), "-root") || !strings.Contains(err.Error(), "required") {
				t.Errorf("checkRootRequirement(%q, %v) err = %v, want mention of -root required", tc.network, tc.rootSet, err)
			}
		})
	}
}

func TestRootExplicitlySet(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want bool
	}{
		"no args":         {nil, false},
		"root set":        {[]string{"-root", "x"}, true},
		"root set equals": {[]string{"-root=x"}, true},
		"other flag only": {[]string{"-v"}, false},
	} {
		name, tc := name, tc
		t.Run(name, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			fs.SetOutput(os.Stderr)
			fs.String("root", "/", "root dir")
			fs.Bool("v", false, "verbose")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatalf("parse %v: %v", tc.args, err)
			}
			if got := rootExplicitlySet(fs); got != tc.want {
				t.Errorf("rootExplicitlySet after parse %v = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestListenDescription(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  listenConfig
		want string
	}{
		"vsock": {listenConfig{network: "vsock", vsockPort: 46759}, "vsock port 46759"},
		"tcp":   {listenConfig{network: "tcp", address: "127.0.0.1:3333"}, "tcp 127.0.0.1:3333"},
		"unix":  {listenConfig{network: "unix", address: "/tmp/tether.sock"}, "unix /tmp/tether.sock"},
	} {
		if got := listenDescription(tc.cfg); got != tc.want {
			t.Errorf("%s: listenDescription() = %q, want %q", name, got, tc.want)
		}
	}
}
