package store

import (
	"fmt"
	"strings"
	"testing"
)

func TestChunkPlainTextGolden(t *testing.T) {
	r := strings.Repeat
	lines := func(n int, f func(i int) string) string {
		out := make([]string, n)
		for i := range out {
			out[i] = f(i)
		}
		return strings.Join(out, "\n")
	}

	checkPlain(t, "pt1", ChunkPlainText("alpha one\nalpha two\n\nbeta one\n\n  \n\ngamma one\ngamma two", 20), []golden{
		{"alpha one", false, 19, "f5fb195ae410"},
		{"beta one", false, 8, "0b467e2c5890"},
		{"gamma one", false, 19, "a4096bb5bbb0"},
	})
	checkPlain(t, "pt2", ChunkPlainText(lines(45, func(i int) string { return fmt.Sprintf("line %d", i+1) }), 20), []golden{
		{"line 1", false, 150, "92ccbe470b6f"},
		{"line 19", false, 159, "42cb3d357b9d"},
		{"line 37", false, 71, "e51c35f213b9"},
	})
	checkPlain(t, "pt3", ChunkPlainText("short\noutput", 20), []golden{
		{"Output", false, 12, "21d4d13b6bf8"},
	})
	checkPlain(t, "pt4", ChunkPlainText("head\n"+r("x", 5000)+" "+r("y", 5000)+"\ntail", 20), []golden{
		{"Output", false, 4, "9f2e6d33a371"},
		{"Output (2.1)", false, 4096, "a2e659dacb46"},
		{"Output (3.2)", false, 4096, "443c0d8c55e2"},
		{"Output (4.3)", false, 1809, "10af494c33de"},
		{"Output (5)", false, 4, "0c62f876ef1d"},
	})
	p80 := "s1 " + r("p", 77)
	checkPlain(t, "pt5", ChunkPlainText("s1 "+r("p", 4500)+"\n\nsec two\n\nsec three", 20), []golden{
		{p80, false, 4096, "4362514a60d5"},
		{p80 + " (2.2)", false, 407, "04aa9474a367"},
		{"sec two", false, 7, "4f47c669ee8c"},
		{"sec three", false, 9, "c993fc189ef6"},
	})
	pt6 := lines(30, func(i int) string {
		if i == 0 {
			return ""
		}
		return fmt.Sprintf("%s %d", r("w", 300), i)
	})
	checkPlain(t, "pt6", ChunkPlainText(pt6, 20), []golden{
		{"Lines 1-20", false, 3943, "8d343a32cd22"},
		{"Lines 1-20 (2)", false, 1823, "8f47b7d9052d"},
		{r("w", 80), false, 3647, "41f582236db0"},
	})
	checkPlain(t, "pt7", ChunkPlainText(r("日本語テキスト", 400)+"\nend", 20), []golden{
		{"Output", false, 4095, "7692b63703f2"},
		{"Output (2.2)", false, 4095, "7692b63703f2"},
		{"Output (3.3)", false, 210, "2a8ca8bd94e6"},
		{"Output (4)", false, 3, "361e48d0308f"},
	})
	if got := ChunkPlainText(" \n\t\n", 20); got != nil {
		t.Fatalf("blank input gave %v", got)
	}
}

func TestSpanTitlesEmpty(t *testing.T) {
	for _, c := range ChunkSpans("first line\nsecond line\n"+strings.Repeat("x", 3000), 1024) {
		if c.Title != "" {
			t.Errorf("span title %q, want empty", c.Title)
		}
	}
}

func TestPlainTextTitlesEmpty(t *testing.T) {
	sections := strings.Repeat("A section heading\nbody of the section\n\n", 6)
	long := strings.Repeat("a line of plain output\n", 200)
	for name, text := range map[string]string{"sections": sections, "short": "one\ntwo", "long": long} {
		cs := ChunkPlainText(text, 0)
		if len(cs) == 0 {
			t.Fatalf("%s: no chunks", name)
		}
		for _, c := range cs {
			if c.Title != "" {
				t.Errorf("%s: title %q, want empty", name, c.Title)
			}
		}
	}
}
