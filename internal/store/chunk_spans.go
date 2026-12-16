package store

import (
	"strings"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// OutputChunkBytes is the chunk size of ctx_execute and ctx_batch output. A
// preview or a batch query's share is a little under ChunkMaxBytes, so a full
// 4096 B chunk would never fit it (PR 6a spec §5).
const OutputChunkBytes = 1024

// ChunkSpans splits text at line ends into pieces of at most maxBytes whose
// concatenation is text, so a preview built from them never repeats lines
// (upstream surface spec §2.2). A longer line is cut at UTF-8 boundaries. The
// title is the piece's first non-blank line, trimmed and cut to
// chunkTitleMaxChars, else "Output". An empty text gives nil.
func ChunkSpans(text string, maxBytes int) []Chunk {
	var out []Chunk
	add := func(piece string) {
		title := "Output"
		for line := range strings.Lines(piece) {
			if t := hookio.JSTrim(line); t != "" {
				title = u16prefix(t, chunkTitleMaxChars)
				break
			}
		}
		out = append(out, Chunk{Title: title, Content: piece})
	}
	start, end := 0, 0 // the current piece is text[start:end]
	for line := range strings.Lines(text) {
		if end-start+len(line) <= maxBytes {
			end += len(line)
			continue
		}
		if end > start {
			add(text[start:end])
			start = end
		}
		for len(line) > maxBytes {
			cut := maxBytes
			for cut > 0 && !utf8.RuneStart(line[cut]) {
				cut--
			}
			if cut == 0 { // no rune start in reach (invalid UTF-8): cut at the limit so the loop moves on
				cut = maxBytes
			}
			add(line[:cut])
			line = line[cut:]
			start += cut
		}
		end = start + len(line)
	}
	if end > start {
		add(text[start:end])
	}
	return out
}
