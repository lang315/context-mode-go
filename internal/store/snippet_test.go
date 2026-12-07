package store

import (
	"reflect"
	"strings"
	"testing"
)

func TestDistinctiveTermsGolden(t *testing.T) {
	s := openTest(t)
	md := strings.Join([]string{
		"# A\nalpha_beta gamma delta shared_term common",
		"# B\nalpha_beta epsilon delta shared_term common",
		"# C\nzeta eta theta longidentifiername common",
		"# D\nzeta iota kappa longidentifiername common",
		"# E\nlambda iota kappa common",
	}, "\n")
	res, err := s.Index(tk("p"), "terms", ChunkMarkdown(md, ChunkMaxBytes))
	if err != nil || res.TotalChunks != 5 {
		t.Fatalf("index: %+v %v", res, err)
	}
	// Expected values from TS getDistinctiveTerms(sourceId) and (sourceId, 3).
	got, err := s.DistinctiveTerms(res.SourceID, 40)
	want := []string{"alpha_beta", "shared_term", "longidentifiername", "delta", "kappa", "zeta", "iota"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("DistinctiveTerms = %q, %v; want %q", got, err, want)
	}
	got, _ = s.DistinctiveTerms(res.SourceID, 3)
	if !reflect.DeepEqual(got, want[:3]) {
		t.Fatalf("DistinctiveTerms(3) = %q", got)
	}
	small, _ := s.Index(tk("p"), "small", []Chunk{{Title: "a", Content: "alpha"}, {Title: "b", Content: "alpha"}})
	if got, err := s.DistinctiveTerms(small.SourceID, 40); got != nil || err != nil {
		t.Fatalf("small source = %q %v", got, err)
	}
	if got, err := s.DistinctiveTerms(9999, 40); got != nil || err != nil {
		t.Fatalf("missing source = %q %v", got, err)
	}
}
