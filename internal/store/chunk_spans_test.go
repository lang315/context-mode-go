package store

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChunkSpansConcat(t *testing.T) {
	var lines strings.Builder
	for i := range 1000 {
		lines.WriteString("line number " + strings.Repeat("x", i%7) + "\n")
	}
	for _, text := range []string{
		lines.String(),
		strings.Repeat("é", 4500), // one 9000-byte line
		"first\nsecond\nno trailing newline",
		"\n\n",
	} {
		chunks := ChunkSpans(text, 4096)
		var join strings.Builder
		for _, c := range chunks {
			if len(c.Content) > 4096 || !utf8.ValidString(c.Content) {
				t.Errorf("piece of %d bytes, valid %v", len(c.Content), utf8.ValidString(c.Content))
			}
			join.WriteString(c.Content)
		}
		if join.String() != text {
			t.Errorf("join of %d pieces != input (%d bytes)", len(chunks), len(text))
		}
	}
	if c := ChunkSpans("\n\n", 4096); len(c) != 1 || c[0].Title != "Output" {
		t.Errorf("blank text: %+v", c)
	}
	if c := ChunkSpans("  hello  \nworld\n", 4096); c[0].Title != "hello" {
		t.Errorf("title = %q", c[0].Title)
	}
	if c := ChunkSpans("", 4096); c != nil {
		t.Errorf("empty: %+v", c)
	}
	// Pieces end at line ends when a line fits.
	for _, c := range ChunkSpans(lines.String(), 4096) {
		if !strings.HasSuffix(c.Content, "\n") {
			t.Errorf("piece does not end at a line end: %q", c.Content[len(c.Content)-10:])
		}
	}
}
