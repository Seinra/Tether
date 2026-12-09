package localfs

// Windows-only pins for the PATHEXT/shebang heuristic (S3 read path).
// Extension cases use real files staged in t.TempDir(); the PATHEXT
// override case is sandboxed with t.Setenv (never the real environment).

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHeuristicExec(t *testing.T) {
	shareDir := t.TempDir()
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{name: "app.exe", content: "", want: true},
		{name: "run.CMD", content: "", want: true},
		{name: "script.bat", content: "", want: true},
		{name: "notes.txt", content: "hello\n", want: false},
		{name: "script-noext", content: "#!/bin/sh\necho hi\n", want: true},
		{name: "plain-noext", content: "hello\n", want: false},
		{name: "tool.sh", content: "#!/bin/sh\necho hi\n", want: true},
		{name: "tool-bare.sh", content: "echo hi\n", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fullPath := filepath.Join(shareDir, tc.name)
			if writeErr := os.WriteFile(fullPath, []byte(tc.content), 0666); writeErr != nil {
				t.Fatal(writeErr)
			}
			stat, statErr := os.Lstat(fullPath)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if got := heuristicExec(fullPath, stat); got != tc.want {
				t.Errorf("heuristicExec(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestPathextEnvParsing(t *testing.T) {
	t.Setenv("PATHEXT", ".FOO;.BAR")
	shareDir := t.TempDir()
	for _, tc := range []struct {
		name string
		want bool
	}{
		{name: "custom.foo", want: true},
		{name: "custom.BAR", want: true},
		{name: "custom.exe", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fullPath := filepath.Join(shareDir, tc.name)
			if writeErr := os.WriteFile(fullPath, []byte("x"), 0666); writeErr != nil {
				t.Fatal(writeErr)
			}
			stat, statErr := os.Lstat(fullPath)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if got := heuristicExec(fullPath, stat); got != tc.want {
				t.Errorf("heuristicExec(%s) with PATHEXT=.FOO;.BAR = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
