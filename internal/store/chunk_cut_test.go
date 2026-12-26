package store

import (
	"strings"
	"testing"
)

// A token cut by the chunk limit is still found by its whole spelling.
func TestTokenCutByChunkLimitIsFound(t *testing.T) {
	s := openTest(t)
	const token = "zqxjkvbnmstraddlepqrstuvwx"
	for name, c := range map[string]struct {
		max   int
		chunk func(string) []Chunk
	}{
		"spans": {OutputChunkBytes, func(x string) []Chunk { return ChunkSpans(x, OutputChunkBytes) }},
		"plain": {ChunkMaxBytes, func(x string) []Chunk { return ChunkPlainText(x, 20) }},
	} {
		// one line with no space (minified JSON); the limit falls inside token
		text := strings.Repeat(",", c.max-10) + token + `,"end":2`
		chunks := c.chunk(text)
		if _, err := s.Index(Key{Project: name}, "l", chunks); err != nil {
			t.Fatal(err)
		}
		res, err := s.SearchWithFallback(token, SearchOpts{Project: name, Scope: "project"})
		if err != nil || len(res) == 0 {
			t.Errorf("%s: %d chunks, %d hits, err %v", name, len(chunks), len(res), err)
		}
		var joined strings.Builder
		for _, ch := range chunks {
			joined.WriteString(ch.Content)
		}
		if joined.String() != text {
			t.Errorf("%s: contents changed", name)
		}
	}
}

// The title is at most 128 characters each side of the cut, on rune boundaries.
func TestCutTokenTitleIsBounded(t *testing.T) {
	s := openTest(t)
	title := func(label string, chunks []Chunk) string {
		res, err := s.Index(Key{Project: "p"}, label, chunks)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := s.SourceChunks(res.SourceID)
		if err != nil {
			t.Fatal(err)
		}
		return stored[0].Title
	}
	// the limit of 1023 B falls after 341 runes of 3 bytes
	if got, want := title("long", ChunkSpans(strings.Repeat("ộ", 1000), 1023)), strings.Repeat("ộ", 256); got != want {
		t.Errorf("title is %d bytes, want %d", len(got), len(want))
	}
	if got := title("short", ChunkSpans("ab cd", 3)); got != "" { // cut between tokens
		t.Errorf("title = %q, want none", got)
	}
}
