package store

import (
	"strings"
	"testing"
	"time"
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

// Raw command output can hold any bytes: a long line with no rune start
// (continuation bytes) must still be cut, and the pieces join back to it.
func TestChunkSpansInvalidUTF8(t *testing.T) {
	for _, b := range []string{"\xff", "\x80"} {
		text := strings.Repeat(b, 10*1024)
		done := make(chan []Chunk, 1)
		go func() { done <- ChunkSpans(text, 4096) }()
		select {
		case cs := <-done:
			var joined strings.Builder
			for _, c := range cs {
				if len(c.Content) == 0 || len(c.Content) > 4096 {
					t.Errorf("%q: piece of %d bytes", b, len(c.Content))
				}
				joined.WriteString(c.Content)
			}
			if joined.String() != text {
				t.Errorf("%q: pieces do not join back to the input", b)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: ChunkSpans did not return", b)
		}
	}
}
