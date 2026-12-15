package qids

import (
	"testing"

	"github.com/Seinra/Tether/tether"
)

func TestGen(t *testing.T) {
	g := &PathGenerator{}
	m1 := NewMapper(g)
	m2 := NewMapper(g)

	for _, tt := range []struct {
		m    *Mapper
		q    tether.QID
		want tether.QID
	}{
		{m: m1, q: tether.QID{Type: tether.TypeDir, Version: 0, Path: 0}, want: tether.QID{Type: tether.TypeDir, Version: 0, Path: 1}},
		{m: m1, q: tether.QID{Type: tether.TypeDir, Version: 0, Path: 0}, want: tether.QID{Type: tether.TypeDir, Version: 0, Path: 1}},
		{m: m1, q: tether.QID{Type: tether.TypeDir, Version: 5, Path: 0}, want: tether.QID{Type: tether.TypeDir, Version: 5, Path: 1}},
		{m: m2, q: tether.QID{Type: tether.TypeDir, Version: 0, Path: 0}, want: tether.QID{Type: tether.TypeDir, Version: 0, Path: 2}},
		{m: m2, q: tether.QID{Type: tether.TypeDir, Version: 0, Path: 0}, want: tether.QID{Type: tether.TypeDir, Version: 0, Path: 2}},
		{m: m1, q: tether.QID{Type: tether.TypeDir, Version: 1, Path: 1}, want: tether.QID{Type: tether.TypeDir, Version: 1, Path: 3}},
		{m: m2, q: tether.QID{Type: tether.TypeDir, Version: 1, Path: 1}, want: tether.QID{Type: tether.TypeDir, Version: 1, Path: 4}},
	} {
		if got := tt.m.QIDFor(tt.q); got != tt.want {
			t.Errorf("QIDFor(%v) = %v, want %v", tt.q, got, tt.want)
		}
	}
}
