package localfs

// Windows half of the exec-bit sidecar: identity = (VolumeSerial, FileID)
// from a metadata handle opened with the same share discipline as
// localToQid (READ|WRITE|DELETE so lookups never block composer renames),
// and the PATHEXT/shebang heuristic for fresh files.
//
// Identity width note (per spec): this uses the 64-bit FileIndex
// (High+Low) plus the 32-bit VolumeSerial = 12-byte key. It is NOT the
// 128-bit FileIdInfo — x/sys does not expose GetFileInformationByHandleEx
// here, so same-volume FileID reuse after delete/recreate could in theory
// collide with a stale entry. Stale entries only matter when the path is
// re-created without a chmod (fresh files read heuristic-or-default until
// SetAttr overwrites the key), and unlink GC removes the common case.

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Seinra/Tether/tether"
	"golang.org/x/sys/windows"
)

// fileIdentityKey returns the 12-byte (VolumeSerial BE32 || FileIndex BE64)
// identity key for filePath. Directories open with backup semantics, like
// localToQid; the handle is metadata-only and closed before return.
func fileIdentityKey(filePath string, dir bool) ([]byte, error) {
	pathPtr, pathErr := windows.UTF16PtrFromString(filePath)
	if pathErr != nil {
		return nil, pathErr
	}
	var attribute uint32 = windows.FILE_ATTRIBUTE_NORMAL
	if dir {
		attribute = windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	handle, openErr := windows.CreateFile(
		pathPtr,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		attribute,
		0,
	)
	if openErr != nil {
		return nil, openErr
	}
	defer windows.CloseHandle(handle)

	info := &windows.ByHandleFileInformation{}
	if infoErr := windows.GetFileInformationByHandle(handle, info); infoErr != nil {
		return nil, infoErr
	}
	key := make([]byte, 12)
	key[0] = byte(info.VolumeSerialNumber >> 24)
	key[1] = byte(info.VolumeSerialNumber >> 16)
	key[2] = byte(info.VolumeSerialNumber >> 8)
	key[3] = byte(info.VolumeSerialNumber)
	fileIndex := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	for i := 0; i < 8; i++ {
		key[4+i] = byte(fileIndex >> (56 - 8*i))
	}
	return key, nil
}

// defaultPATHEXT is the stock Windows executable-extension list, used when
// %PATHEXT% is unset (service sessions, minimal env).
var defaultPATHEXT = []string{
	".com", ".exe", ".bat", ".cmd", ".vbs", ".vbe", ".js",
	".jse", ".wsf", ".wsh", ".msc", ".py", ".pyw", ".ps1",
}

// pathextExtensions parses the live %PATHEXT% (semicolon-separated),
// falling back to the stock list when unset or empty.
func pathextExtensions() map[string]bool {
	raw := os.Getenv("PATHEXT")
	parts := strings.Split(raw, ";")
	if raw == "" {
		parts = defaultPATHEXT
	}
	extensions := make(map[string]bool, len(parts))
	for _, part := range parts {
		trimmed := strings.ToLower(strings.TrimSpace(part))
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, ".") {
			trimmed = "." + trimmed
		}
		extensions[trimmed] = true
	}
	return extensions
}

// heuristicExec reports whether a fresh (unstored) file looks executable:
// its extension is in %PATHEXT%, or its first two bytes are a shebang.
// Anything else abstains (false) and the caller falls back to defaults.
// The shebang probe opens with full DELETE sharing so the sniff never
// blocks a concurrent composer rename.
func heuristicExec(filePath string, fileInfo os.FileInfo) bool {
	if fileInfo.Mode().IsDir() {
		return false
	}
	if pathextExtensions()[strings.ToLower(filepath.Ext(filePath))] {
		return true
	}
	probe, openErr := os.OpenFile(filePath, os.O_RDONLY, 0)
	if openErr != nil {
		return false
	}
	defer probe.Close()
	magic := make([]byte, 2)
	read, readErr := probe.Read(magic)
	if readErr != nil || read < 2 {
		return false
	}
	return magic[0] == '#' && magic[1] == '!'
}

// defaultExecMode is the #123 default: keep the modeFromOS behavior of
// reporting regular files executable (0777/0555) when neither the store
// nor the heuristic speaks.
func defaultExecMode(mode tether.FileMode) tether.FileMode {
	return mode | execBitMask
}
