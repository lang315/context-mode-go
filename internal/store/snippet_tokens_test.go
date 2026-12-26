package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func logWith(target string) string {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "[10:00:%02d] INFO step %d ok: compiled module m%d.js in %d ms\n", i, i, i, 10+i)
	}
	return b.String() + target
}

// A hit the store matched by stem or without accents shows the matched line.
func TestSnippetShowsTokenizerMatch(t *testing.T) {
	const (
		nfd = "LO\u0302\u0303I bu\u031bo\u031b\u0301c 41: kho\u0302ng ke\u0302\u0301t no\u0302\u0301i" // decomposed
		vi  = "[10:00:41] LỖI bước 41: không kết nối được máy chủ"
	)
	for i, c := range []struct{ query, line string }{
		{"failing", "[10:00:41] ERROR step 41 failed: module m41.js exited 1"},
		{"deploiement", "[10:00:41] ERREUR étape 41: échec du déploiement"},
		{"déploiement", "[10:00:41] ERREUR etape 41: echec du deploiement"},
		{"loi ket noi", vi},
		{"đuoc may chu", vi}, // đ is a letter of its own: only the accents fold
		{"loi ket noi", nfd},
		{"lỗi kết nối", nfd},
		{"lo\u0302\u0303i", vi},
	} {
		s := openTest(t)
		if _, err := s.Index(Key{Project: "p"}, "l", ChunkSpans(logWith(c.line), ChunkMaxBytes)); err != nil {
			t.Fatal(err)
		}
		res, err := s.SearchWithFallback(c.query, SearchOpts{Project: "p", Scope: "project"})
		if err != nil || len(res) != 1 {
			t.Fatalf("%d %q: %d hits, err %v", i, c.query, len(res), err)
		}
		if got := s.Snippet(res[0].Content, c.query, SnippetMaxBytes); !strings.Contains(got, c.line) {
			t.Errorf("%d %q: snippet misses the line, starts %q", i, c.query, got[:60])
		}
	}
}

// A page of 20 hits, each a 4 KB chunk of Vietnamese log lines.
func BenchmarkSnippetPage(b *testing.B) {
	var sb strings.Builder
	for i := 0; sb.Len() < ChunkMaxBytes-200; i++ {
		fmt.Fprintf(&sb, "[10:%02d] INFO bước %d: đã biên dịch mô-đun m%d.js trong %d ms\n", i, i, i*7, 10+i)
	}
	chunk := sb.String() + "[10:00:41] LỖI bước 41: không kết nối được máy chủ"
	s, err := Open(filepath.Join(b.TempDir(), "cmgo.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	for name, q := range map[string]string{"literal": "kết nối máy chủ", "accentless": "loi ket noi may chu"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				for range 20 {
					s.Snippet(chunk, q, SnippetMaxBytes)
				}
			}
		})
	}
}

// The tokenizer table's memory never shrinks, so a huge body is not put in it.
func TestSnippetSkipsTokenizerForHugeBody(t *testing.T) {
	s := openTest(t)
	const line = "LỖI không kết nối được"
	for _, c := range []struct {
		filler int // lines before the match
		shown  bool
	}{{100, true}, {3000, false}} {
		body := strings.Repeat("INFO step ok: compiled module\n", c.filler) + "\n" + line
		if got := s.Snippet(body, "loi ket noi", SnippetMaxBytes); strings.Contains(got, line) != c.shown {
			t.Errorf("%d B body: match shown %v, want %v", len(body), !c.shown, c.shown)
		}
	}
}
