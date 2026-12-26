package store

import (
	"strings"
	"unicode/utf8"
)

// OutputChunkBytes is the chunk size of ctx_execute and ctx_batch output. A
// preview or a batch query's share is a little under ChunkMaxBytes, so a full
// 4096 B chunk would never fit it (PR 6a spec §5).
const OutputChunkBytes = 1024

// ChunkSpans splits text at line ends into pieces of at most maxBytes whose
// concatenation is text, so a preview built from them never repeats lines
// (upstream surface spec §2.2). A longer line is cut at UTF-8 boundaries. The
// title is empty, as v2's text chunks are (PR 6b spec §6). An empty text gives nil.
func ChunkSpans(text string, maxBytes int) []Chunk {
	var out []Chunk
	add := func(piece string) { out = append(out, Chunk{Content: piece}) }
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
			out[len(out)-1].cut = tokenAcross(text, start+cut)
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

// tokenSideMax bounds the runes tokenAcross takes on each side of a cut.
const tokenSideMax = 128

// tokenAcross is the token that a chunk cut at byte at splits, "" when the cut
// falls between two tokens. A split token is whole in neither chunk, so the
// chunk before the cut is stored with it as its title (insertSource), which
// both FTS tables index and no reply shows (U:index/chunk.ts tokenAcross, #1596).
func tokenAcross(s string, at int) string {
	a, b := at, at
	for n := 0; a > 0 && n < tokenSideMax; n++ {
		r, w := utf8.DecodeLastRuneInString(s[:a])
		if !wordRune(r) {
			break
		}
		a -= w
	}
	for n := 0; b < len(s) && n < tokenSideMax; n++ {
		r, w := utf8.DecodeRuneInString(s[b:])
		if !wordRune(r) {
			break
		}
		b += w
	}
	if a == at || b == at {
		return ""
	}
	return s[a:b]
}

// wordRune: ASCII letters, digits and "_", and every non-ASCII rune.
func wordRune(r rune) bool {
	return r >= utf8.RuneSelf || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
