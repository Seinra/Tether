//go:build !windows

package localfs

import "os"

// openLocalFile is the non-Windows data-open path: plain os.OpenFile.
// Linux behavior is byte-identical by construction (pin for T2/T3).
func openLocalFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, perm)
}

// renameFile is the non-Windows rename path: plain os.Rename (POSIX).
// Linux behavior is byte-identical by construction (pin for T2/T3).
func renameFile(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}
