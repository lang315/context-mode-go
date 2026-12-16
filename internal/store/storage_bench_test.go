package store

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

// benchChunks makes n chunks of 12 words from a 2,000-word vocabulary; every
// 100th chunk also holds the three query words.
func benchChunks(rnd *rand.Rand, n int) []Chunk {
	cs := make([]Chunk, n)
	for i := range cs {
		words := make([]string, 0, 15)
		for j := 0; j < 12; j++ {
			words = append(words, fmt.Sprintf("w%04d", rnd.Intn(2000)))
		}
		if i%100 == 0 {
			words = append(words, "quasar", "nebula", "zenith")
		}
		cs[i] = Chunk{Title: fmt.Sprintf("section %d", rnd.Intn(1000)), Content: strings.Join(words, " ")}
	}
	return cs
}

// benchDB indexes sources x perSource chunks (20k in total) in a temp file.
func benchDB(b *testing.B, sources, perSource int) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "cmgo.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < sources; i++ {
		if _, err := s.Index(tk("/p"), fmt.Sprintf("src%04d", i), benchChunks(rnd, perSource)); err != nil {
			b.Fatal(err)
		}
	}
	return s
}

// BenchmarkSearchTrigram is a pooled search (what ctx_search runs) for a
// three-word query that about 1% of 20k chunks match, in two shapes.
func BenchmarkSearchTrigram(b *testing.B) {
	for _, shape := range []struct {
		name         string
		sources, per int
	}{{"200x100", 200, 100}, {"2x10000", 2, 10000}} {
		b.Run(shape.name, func(b *testing.B) {
			s := benchDB(b, shape.sources, shape.per)
			o := SearchOpts{Project: "/p", Worktree: "/p", Scope: "project", Limit: 3}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := s.SearchWithFallback("quasar nebula zenith", o)
				if err != nil || len(res) == 0 {
					b.Fatalf("hits %d, %v", len(res), err)
				}
			}
		})
	}
}

// BenchmarkReindexSource re-indexes one existing 100-chunk label in a 20k-chunk
// DB, so replaceSource deletes that source's chunks.
func BenchmarkReindexSource(b *testing.B) {
	s := benchDB(b, 200, 100)
	rnd := rand.New(rand.NewSource(2))
	cs := benchChunks(rnd, 100)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Index(tk("/p"), "src0100", cs); err != nil {
			b.Fatal(err)
		}
	}
}
