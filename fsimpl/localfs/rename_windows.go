package localfs

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openLocalFile opens path with Windows sharing suitable for the 9P
// composer flow (T1).
//
// Final flag set for data opens: access per open mode (GENERIC_READ and/or
// GENERIC_WRITE, FILE_APPEND_DATA for O_APPEND without O_TRUNC),
// share READ|WRITE|DELETE (FILE_SHARE_DELETE added to Go's stdlib default
// of READ|WRITE so an open file never blocks a later rename/replace;
// pre-existing READ/WRITE sharing is kept), creation per O_CREAT/O_EXCL
// (CREATE_NEW with OPEN_REPARSE_POINT / OPEN_ALWAYS / OPEN_EXISTING),
// FILE_ATTRIBUTE_NORMAL (READONLY when perm lacks owner-write),
// FILE_FLAG_BACKUP_SEMANTICS on read opens (directories), non-inheritable
// handle (CLOEXEC parity with os.OpenFile).
//
// The flag mapping mirrors os/syscall.Open so behavior outside sharing is
// unchanged; only the share mode gains DELETE.
func openLocalFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	accessFlags := flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR)
	var access uint32
	switch accessFlags {
	case os.O_RDONLY:
		access = windows.GENERIC_READ
	case os.O_WRONLY:
		access = windows.GENERIC_WRITE
	case os.O_RDWR:
		access = windows.GENERIC_READ | windows.GENERIC_WRITE
	}
	if flag&os.O_CREATE != 0 {
		access |= windows.GENERIC_WRITE
	}
	if flag&os.O_APPEND != 0 {
		if flag&os.O_TRUNC == 0 {
			access &^= windows.GENERIC_WRITE
		}
		access |= windows.FILE_APPEND_DATA | windows.FILE_WRITE_ATTRIBUTES |
			windows.FILE_WRITE_EA | windows.STANDARD_RIGHTS_WRITE | windows.SYNCHRONIZE
	}

	sharemode := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)

	var attrs uint32 = windows.FILE_ATTRIBUTE_NORMAL
	if perm&0o200 == 0 {
		attrs = windows.FILE_ATTRIBUTE_READONLY
	}
	if accessFlags != os.O_WRONLY && accessFlags != os.O_RDWR {
		// Read opens (including directories) need backup semantics.
		attrs |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	if flag&os.O_SYNC != 0 {
		attrs |= windows.FILE_FLAG_WRITE_THROUGH
	}

	var createmode uint32
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == (os.O_CREATE | os.O_EXCL):
		createmode = windows.CREATE_NEW
		attrs |= windows.FILE_FLAG_OPEN_REPARSE_POINT // do not follow symlinks
	case flag&os.O_CREATE != 0:
		createmode = windows.OPEN_ALWAYS
	default:
		createmode = windows.OPEN_EXISTING
	}

	pathp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(pathp, access, sharemode, nil, createmode, attrs, 0)
	if h == windows.InvalidHandle {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	// A valid handle may arrive with ERROR_ALREADY_EXISTS (OPEN_ALWAYS
	// opening an existing file); that is success for the open itself.
	existed := err == windows.ERROR_ALREADY_EXISTS

	f := os.NewFile(uintptr(h), path)
	if f == nil {
		_ = windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: windows.ERROR_INVALID_HANDLE}
	}
	if flag&os.O_TRUNC != 0 &&
		(createmode == windows.OPEN_EXISTING || (createmode == windows.OPEN_ALWAYS && existed)) {
		if terr := f.Truncate(0); terr != nil {
			_ = f.Close()
			return nil, &os.PathError{Op: "open", Path: path, Err: terr}
		}
	}
	return f, nil
}

// fileRenameInfo mirrors FILE_RENAME_INFO for SetFileInformationByHandle
// with FileRenameInfo: ReplaceIfExists selects replace-existing semantics.
type fileRenameInfo struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

// renameByHandle renames oldPath to newPath via SetFileInformationByHandle
// (FileRenameInfo + replace-existing) on the same volume (T2). The source
// is opened with DELETE access and READ|WRITE|DELETE sharing plus backup
// semantics (directories), so the rename works POSIX-style while handles
// are open. RootDirectory is NULL and FileName carries the full target
// path. Cross-volume renames fail here and fall back to os.Rename.
func renameByHandle(oldPath, newPath string) error {
	oldp, err := windows.UTF16PtrFromString(oldPath)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(oldp,
		windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	newUTF16, err := windows.UTF16FromString(newPath)
	if err != nil {
		return err
	}
	// UTF16FromString appends a NUL; FileNameLength excludes it.
	name := newUTF16[:len(newUTF16)-1]
	fileNameLen := len(name) * 2
	var dummy fileRenameInfo
	bufSize := int(unsafe.Offsetof(dummy.FileName)) + fileNameLen
	// Zero-tail slack (vsock-listen L8): under concurrent same-dir load the
	// target has been observed gaining heap-suffixed garbage, consistent
	// with an over-read past FileNameLength treated as NUL-terminated
	// (truncated names stay exact; illegal bytes fail safe to the os.Rename
	// fallback below). The extra tail only adds trailing NULs, and the
	// length argument is unchanged, so consumers that honor FileNameLength
	// behave identically.
	buf := make([]byte, bufSize+4096)
	info := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	info.ReplaceIfExists = 1
	info.RootDirectory = 0
	info.FileNameLength = uint32(fileNameLen)
	dst := (*[1 << 20]uint16)(unsafe.Pointer(&info.FileName[0]))[:len(name):len(name)]
	copy(dst, name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, &buf[0], uint32(bufSize))
}

// renameFile is the Windows rename path (T2): POSIX rename by handle
// (same volume, replace-existing, works while open) with fallback to
// os.Rename (MoveFileEx with REPLACE_EXISTING) for out-of-volume moves.
// Either leg replaces an existing target.
func renameFile(oldPath, newPath string) error {
	if err := renameByHandle(oldPath, newPath); err == nil {
		return nil
	}
	return os.Rename(oldPath, newPath)
}
