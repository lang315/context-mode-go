package store

import "testing"

func TestSourceHandle(t *testing.T) {
	for id, want := range map[int64]string{1: "s1", 35: "sz", 36: "s10"} {
		if got := SourceHandle(id); got != want {
			t.Errorf("SourceHandle(%d) = %q, want %q", id, got, want)
		}
	}
	for h, want := range map[string]int64{"s10": 36, "s1z": 71, "s1": 1} {
		if got, ok := ParseSourceHandle(h); !ok || got != want {
			t.Errorf("ParseSourceHandle(%q) = %d, %v, want %d", h, got, ok, want)
		}
	}
	for _, h := range []string{"s010", "s0", "S1", "s", "s-1", "s1.5", "s" + "12345678901", "sA", "s+1", " s1"} {
		if got, ok := ParseSourceHandle(h); ok {
			t.Errorf("ParseSourceHandle(%q) = %d, true; want refused", h, got)
		}
	}
}
