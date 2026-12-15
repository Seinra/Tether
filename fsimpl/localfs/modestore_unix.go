//go:build !windows

package localfs

// Unix half of the exec-bit sidecar: identity = (dev, ino) from Lstat,
// mirroring the localToQid encoding input. Unix files carry real exec
// bits, so the heuristic always abstains and the default is the base mode
// unchanged — the store only ever re-asserts what a 9P SetAttr already
// chmodded, keeping Linux behavior byte-identical when the store is empty.

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"

	"github.com/Seinra/Tether/tether"
)

// errUnsupportedStat guards fileIdentityKey against non-stat_t Sys values.
var errUnsupportedStat = errors.New("localfs: unsupported stat_t for file identity")

// fileIdentityKey returns the 16-byte (dev BE64 || ino BE64) identity key
// for filePath.
func fileIdentityKey(filePath string, _ bool) ([]byte, error) {
	stat, statErr := os.Lstat(filePath)
	if statErr != nil {
		return nil, statErr
	}
	raw, ok := stat.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errUnsupportedStat
	}
	key := make([]byte, 16)
	binary.BigEndian.PutUint64(key[0:8], uint64(raw.Dev))
	binary.BigEndian.PutUint64(key[8:16], raw.Ino)
	return key, nil
}

// heuristicExec always abstains on unix: real exec bits exist, so no guess
// is ever needed.
func heuristicExec(_ string, _ os.FileInfo) bool {
	return false
}

// defaultExecMode keeps the base mode: unix InfoToStat already reports the
// true permission bits.
func defaultExecMode(mode tether.FileMode) tether.FileMode {
	return mode
}
