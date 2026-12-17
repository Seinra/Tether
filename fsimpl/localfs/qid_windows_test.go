package localfs

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMixVolumeFileIndex pins LT-R3-qid-path-alias (T10, owner HITL
// approved 2026-12-17): the same FileIndex on different volumes must
// produce different QID paths, deterministically.
func TestMixVolumeFileIndex(t *testing.T) {
	const fileIndex = uint64(0x1122334455667788)
	a := mixVolumeFileIndex(0x11111111, fileIndex)
	b := mixVolumeFileIndex(0x22222222, fileIndex)
	if a == b {
		t.Errorf("mix(volumeA, idx) == mix(volumeB, idx) = %d, want distinct keys per volume", a)
	}
	if again := mixVolumeFileIndex(0x11111111, fileIndex); again != a {
		t.Errorf("mix not deterministic: first %d, again %d", a, again)
	}
	if other := mixVolumeFileIndex(0x11111111, fileIndex+1); other == a {
		t.Errorf("mix(volume, idx) == mix(volume, idx+1) = %d, want distinct keys per index", a)
	}
	if zeroVol := mixVolumeFileIndex(0, fileIndex); zeroVol == a {
		t.Errorf("mix(0, idx) == mix(volumeA, idx) = %d, want volume to participate", a)
	}
}

// TestLocalToQidStableAndDistinct: the same file yields the same QID
// across calls (rename-stable identity input), distinct live files
// yield distinct QIDs.
func TestLocalToQidStableAndDistinct(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.txt")
	pathB := filepath.Join(dir, "b.txt")
	for _, p := range []string{pathA, pathB} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	infoA, err := os.Lstat(pathA)
	if err != nil {
		t.Fatal(err)
	}
	qidA1, err := localToQid(pathA, infoA)
	if err != nil {
		t.Fatal(err)
	}
	qidA2, err := localToQid(pathA, infoA)
	if err != nil {
		t.Fatal(err)
	}
	if qidA1 != qidA2 {
		t.Errorf("localToQid not stable: %d != %d", qidA1, qidA2)
	}
	infoB, err := os.Lstat(pathB)
	if err != nil {
		t.Fatal(err)
	}
	qidB, err := localToQid(pathB, infoB)
	if err != nil {
		t.Fatal(err)
	}
	if qidA1 == qidB {
		t.Errorf("distinct live files share QID %d", qidA1)
	}
}
