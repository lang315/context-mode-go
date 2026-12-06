package store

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
