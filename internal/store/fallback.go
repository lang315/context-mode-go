package store

import (
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// fuzzyCacheSize: ContentStore.FUZZY_CACHE_SIZE (ST:471).
const fuzzyCacheSize = 256

// withOrd fills Ord: the hit's chunk position in its source, by rowid. With
// first_chunk it is the offset into the source's range.
func (s *Store) withOrd(res []SearchResult) ([]SearchResult, error) {
	for i := range res {
		if f := res[i].firstChunk; f.Valid && res[i].ChunkID >= f.Int64 && res[i].ChunkID < f.Int64+int64(res[i].chunkCount) {
			res[i].Ord = int(res[i].ChunkID - f.Int64)
			continue
		}
		if err := s.db.QueryRow("SELECT count(*) FROM chunks WHERE source_id = ? AND rowid < ?", res[i].SourceID, res[i].ChunkID).Scan(&res[i].Ord); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// fuzzyCorrect returns the closest vocabulary word within the edit-distance
// budget, or "" for none / exact match. LRU-cached (ST:1248-1293).
func (s *Store) fuzzyCorrect(query string) (string, error) {
	word := strings.ToLower(hookio.JSTrim(query))
	n := u16len(word)
	if n < 3 {
		return "", nil
	}
	s.mu.Lock()
	if v, ok := s.fuzzyVals[word]; ok {
		i := slices.Index(s.fuzzyKeys, word)
		s.fuzzyKeys = append(slices.Delete(s.fuzzyKeys, i, i+1), word)
		s.mu.Unlock()
		return v, nil
	}
	s.mu.Unlock()

	maxDist := maxEditDistance(n)
	rows, err := s.db.Query("SELECT word FROM vocabulary WHERE length(word) BETWEEN ? AND ?", n-maxDist, n+maxDist)
	if err != nil {
		return "", err
	}
	var candidates []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return "", err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}

	best, bestDist, exact := "", maxDist+1, false
	w16 := utf16.Encode([]rune(word))
	for _, c := range candidates {
		if c == word {
			exact = true
			break
		}
		if d := levenshtein(w16, utf16.Encode([]rune(c))); d < bestDist {
			best, bestDist = c, d
		}
	}
	result := ""
	if !exact && bestDist <= maxDist {
		result = best
	}

	s.mu.Lock()
	if _, ok := s.fuzzyVals[word]; !ok {
		if len(s.fuzzyKeys) >= fuzzyCacheSize {
			delete(s.fuzzyVals, s.fuzzyKeys[0])
			s.fuzzyKeys = s.fuzzyKeys[1:]
		}
		s.fuzzyKeys = append(s.fuzzyKeys, word)
	}
	s.fuzzyVals[word] = result
	s.mu.Unlock()
	return result, nil
}

// maxEditDistance: ST:144-148.
func maxEditDistance(n int) int {
	switch {
	case n <= 4:
		return 1
	case n <= 12:
		return 2
	}
	return 3
}

// levenshtein over UTF-16 code units (ST:127-142).
func levenshtein(a, b []uint16) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	for i := range prev {
		prev[i] = i
	}
	for i := 1; i <= len(a); i++ {
		curr := make([]int, len(b)+1)
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				curr[j] = prev[j-1]
			} else {
				curr[j] = 1 + min(prev[j], curr[j-1], prev[j-1])
			}
		}
		prev = curr
	}
	return prev[len(b)]
}
