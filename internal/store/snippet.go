package store

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Snippet limits (v2 SNIPPET_MAX_BYTES and SNIPPET_CODE_MAX_BYTES).
const (
	SnippetMaxBytes     = 800
	snippetCodeMaxBytes = 2048
	snippetK1           = 1.2  // BM25 tf saturation
	snippetB            = 0.75 // BM25 length normalisation
	snippetMaxPositions = 4096 // per term; bounds work on a huge single row
)

// u16 is a JS string: UTF-16 code units. The port keeps v2's indexes exact.
type u16 = []uint16

func toU16(s string) u16 { return utf16.Encode([]rune(s)) }

// u16bytes is Buffer.byteLength(s, "utf8"): a lone surrogate takes 3 bytes.
func u16bytes(s u16) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x80:
			n++
		case c < 0x800:
			n += 2
		case c >= 0xd800 && c <= 0xdbff && i+1 < len(s) && s[i+1] >= 0xdc00 && s[i+1] <= 0xdfff:
			n += 4
			i++
		default:
			n += 3
		}
	}
	return n
}

func sIsAlnum(c uint16) bool {
	return (c >= 48 && c <= 57) || (c >= 97 && c <= 122) || (c >= 65 && c <= 90) || c > 127
}
func sIsUpper(c uint16) bool { return c >= 65 && c <= 90 }
func sIsLowerOrDigit(c uint16) bool {
	return (c >= 97 && c <= 122) || (c >= 48 && c <= 57)
}

// snippetTerm is a lower-case query term: weight 2 for a whole symbol, 1 for a
// part or a plain word.
type snippetTerm struct {
	text   u16
	weight float64
	symbol bool
}

// identParts splits an identifier at non-alphanumerics and at lower->Upper.
func identParts(w u16) []u16 {
	var parts []u16
	var cur u16
	for i := 0; i < len(w); i++ {
		c := w[i]
		if !sIsAlnum(c) {
			if len(cur) > 0 {
				parts = append(parts, cur)
			}
			cur = nil
			continue
		}
		if len(cur) > 0 && sIsUpper(c) && sIsLowerOrDigit(w[i-1]) {
			parts = append(parts, cur)
			cur = nil
		}
		cur = append(cur, c)
	}
	if len(cur) > 0 {
		parts = append(parts, cur)
	}
	return parts
}

// snippetTerms: query words to weighted terms, in first-seen order.
func snippetTerms(words []string) []snippetTerm {
	var order []string
	out := map[string]snippetTerm{}
	add := func(text u16, weight float64, symbol bool) {
		if len(text) == 0 {
			return
		}
		key := string(utf16.Decode(text))
		prev, ok := out[key]
		if !ok {
			order = append(order, key)
		}
		if !ok || prev.weight < weight {
			out[key] = snippetTerm{text, weight, symbol}
		}
	}
	lower := func(w u16) u16 { return toU16(strings.ToLower(string(utf16.Decode(w)))) }
	for _, rw := range words {
		raw := toU16(rw)
		a, b := 0, len(raw)
		for a < b && !sIsAlnum(raw[a]) {
			a++
		}
		for b > a && !sIsAlnum(raw[b-1]) {
			b--
		}
		w := raw[a:b]
		if len(w) == 0 {
			continue
		}
		parts := identParts(w)
		if len(parts) > 1 {
			add(lower(w), 2, true)
			for _, p := range parts {
				if len(p) >= 2 {
					add(lower(p), 1, false)
				}
			}
		} else {
			add(lower(w), 1, false)
		}
	}
	res := make([]snippetTerm, len(order))
	for i, k := range order {
		res[i] = out[k]
	}
	return res
}

type snippetBlock struct {
	first, last int
	code        bool
}

func indexU16(s, sub u16, from int) int {
	if len(sub) == 0 {
		return from
	}
	for i := max(from, 0); i+len(sub) <= len(s); i++ {
		if s[i] == sub[0] {
			j := 1
			for j < len(sub) && s[i+j] == sub[j] {
				j++
			}
			if j == len(sub) {
				return i
			}
		}
	}
	return -1
}

func lastIndexU16(s u16, c uint16, from int) int {
	for i := min(from, len(s)-1); i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// tokenMatch gives, for each term, the indexes of the words the store
// tokenizer matches it to.
type tokenMatch func(words, terms []string) [][]int

// buildSnippet is v2's buildSnippet (U:store/snippet.ts:76-280).
func buildSnippet(rowStr string, given []snippetTerm, maxBytes, codeMaxBytes int, match tokenMatch) string {
	if rowStr == "" {
		return ""
	}
	row := toU16(rowStr)
	codeCap := max(maxBytes, codeMaxBytes)
	str := func(a, b int) string { return string(utf16.Decode(row[a:b])) }

	// ---- lines ----
	var ls, le []int
	for p := 0; ; {
		n := -1
		for k := p; k < len(row); k++ {
			if row[k] == '\n' {
				n = k
				break
			}
		}
		ls = append(ls, p)
		if n < 0 {
			le = append(le, len(row))
			break
		}
		le = append(le, n)
		p = n + 1
	}
	L := len(ls)
	lb := make([]int, L)
	cb := make([]int, L)
	acc := 0
	for i := 0; i < L; i++ {
		cb[i] = acc
		if L == 1 {
			lb[i] = u16bytes(row)
		} else {
			lb[i] = u16bytes(row[ls[i]:le[i]])
		}
		acc += lb[i] + 1
	}
	rangeBytes := func(i, j int) int { return cb[j] + lb[j] - cb[i] }
	slice := func(i, j int) string { return str(ls[i], le[j]) }
	at := func(p int) int {
		if p < 0 || p >= len(row) {
			return -1
		}
		return int(row[p])
	}

	// ---- blocks ----
	fenceOf := func(i int) int { // 96, 126 or 0
		p := ls[i]
		end := min(le[i], p+3)
		for p < end && row[p] == 32 {
			p++
		}
		c := at(p)
		if (c != 96 && c != 126) || at(p+1) != c || at(p+2) != c || p+2 >= le[i] {
			return 0
		}
		return c
	}
	blank := func(i int) bool {
		for p := ls[i]; p < le[i]; p++ {
			if c := row[p]; c != 32 && c != 9 && c != 13 {
				return false
			}
		}
		return true
	}
	var blocks []snippetBlock
	fenceClose := map[int]int{}
	for i := 0; i < L; {
		if f := fenceOf(i); f != 0 {
			j := i + 1
			for j < L && fenceOf(j) != f {
				j++
			}
			closed := j < L
			if closed {
				fenceClose[len(blocks)] = j
				blocks = append(blocks, snippetBlock{i, j, true})
				i = j + 1
			} else {
				fenceClose[len(blocks)] = -1
				blocks = append(blocks, snippetBlock{i, L - 1, true})
				i = L
			}
			continue
		}
		if blank(i) {
			i++
			continue
		}
		j := i
		for j+1 < L && !blank(j+1) && fenceOf(j+1) == 0 {
			j++
		}
		blocks = append(blocks, snippetBlock{i, j, false})
		i = j + 1
	}
	if len(blocks) == 0 {
		return clipLine(row, 0, len(row), -1, maxBytes)
	}

	// ---- term positions ----
	lower := toU16(strings.ToLower(rowStr))
	hay := row
	if len(lower) == len(row) {
		hay = lower
	}
	find := func(t snippetTerm) []int {
		var out []int
		if len(t.text) == 0 {
			return out
		}
		for p := indexU16(hay, t.text, 0); p >= 0 && len(out) < snippetMaxPositions; p = indexU16(hay, t.text, p+1) {
			prev := uint16(32)
			if p > 0 {
				prev = row[p-1]
			}
			if !sIsAlnum(prev) || (sIsLowerOrDigit(prev) && sIsUpper(row[p])) {
				out = append(out, p)
			}
		}
		return out
	}
	terms := given
	pos := make([][]int, len(terms))
	for i, t := range terms {
		pos[i] = find(t)
	}
	if match != nil {
		matchPositions(row, hay, terms, pos, match)
	}
	allEmpty := true
	for _, p := range pos {
		if len(p) > 0 {
			allEmpty = false
		}
	}
	if allEmpty { // typo fallback
		var shortened []snippetTerm
		for _, t := range given {
			if len(t.text) >= 5 {
				t.text = t.text[:max(4, len(t.text)-2)]
				shortened = append(shortened, t)
			}
		}
		terms = shortened
		pos = make([][]int, len(terms))
		for i, t := range terms {
			pos[i] = find(t)
		}
	}
	count := func(ti, a, b int) int {
		ps := pos[ti]
		lo, hi := 0, len(ps)
		for lo < hi {
			m := (lo + hi) >> 1
			if ps[m] < a {
				lo = m + 1
			} else {
				hi = m
			}
		}
		n := 0
		for k := lo; k < len(ps) && ps[k] < b; k++ {
			n++
		}
		return n
	}

	// ---- BM25-style block scores ----
	N := len(blocks)
	blen := make([]int, N)
	sum := 0
	for k, bk := range blocks {
		blen[k] = rangeBytes(bk.first, bk.last)
		sum += blen[k]
	}
	avg := float64(sum) / float64(N)
	if avg == 0 || math.IsNaN(avg) {
		avg = 1
	}
	tf := make([][]int, N)
	for k, bk := range blocks {
		tf[k] = make([]int, len(terms))
		for ti := range terms {
			tf[k][ti] = count(ti, ls[bk.first], le[bk.last])
		}
	}
	idf := make([]float64, len(terms))
	for ti := range terms {
		df := 0
		for k := 0; k < N; k++ {
			if tf[k][ti] > 0 {
				df++
			}
		}
		idf[ti] = math.Log(1 + (float64(N-df)+0.5)/(float64(df)+0.5))
	}
	weight := func(ti int, code bool) float64 {
		w := terms[ti].weight
		if terms[ti].symbol && code {
			w *= 2
		}
		return w * idf[ti]
	}
	scores := make([]float64, N)
	for k, bk := range blocks {
		s := 0.0
		norm := snippetK1 * (1 - snippetB + (snippetB*float64(blen[k]))/avg)
		for ti := range terms {
			f := tf[k][ti]
			if f > 0 {
				s += (weight(ti, bk.code) * float64(f) * (snippetK1 + 1)) / (float64(f) + norm)
			}
		}
		scores[k] = s
	}
	best := 0
	for k := 1; k < N; k++ {
		if scores[k] > scores[best] {
			best = k
		}
	}
	bk := blocks[best]
	lineScore := func(i int) float64 {
		s := 0.0
		for ti := range terms {
			if count(ti, ls[i], le[i]) > 0 {
				s += weight(ti, bk.code)
			}
		}
		return s
	}
	firstHit := func(i int) int {
		atp, w := -1, -1.0
		for ti := range terms {
			c := count(ti, ls[i], le[i])
			if c == 0 || weight(ti, bk.code) <= w {
				continue
			}
			ps := pos[ti]
			lo, hi := 0, len(ps)
			for lo < hi {
				m := (lo + hi) >> 1
				if ps[m] < ls[i] {
					lo = m + 1
				} else {
					hi = m
				}
			}
			atp = ps[lo]
			w = weight(ti, bk.code)
		}
		return atp
	}
	bestLine := func(a, b int) int {
		anchor, top := a, -1.0
		for i := a; i <= b; i++ {
			if s := lineScore(i); s > top {
				top, anchor = s, i
			}
		}
		return anchor
	}
	// lineWindow: the best contiguous run of whole lines in [a, b] within budget.
	lineWindow := func(a, b, budget int) (int, int, bool) {
		anchor := bestLine(a, b)
		if lb[anchor] > budget {
			return 0, 0, false
		}
		i, j := anchor, anchor
		for {
			up := i > a && rangeBytes(i-1, j) <= budget
			down := j < b && rangeBytes(i, j+1) <= budget
			if !up && !down {
				break
			}
			switch {
			case up && down:
				if lineScore(i-1) > lineScore(j+1) {
					i--
				} else {
					j++
				}
			case up:
				i--
			default:
				j++
			}
		}
		return i, j, true
	}
	grow := func(k int) string {
		a, b := k, k
		code := blocks[k].code
		fits := func(i, j int, c bool) bool {
			lim := maxBytes
			if c {
				lim = codeCap
			}
			return rangeBytes(blocks[i].first, blocks[j].last) <= lim
		}
		for {
			up := a > 0 && fits(a-1, b, code || blocks[a-1].code)
			down := b < N-1 && fits(a, b+1, code || blocks[b+1].code)
			if !up && !down {
				break
			}
			switch {
			case up && down:
				if scores[a-1] > scores[b+1] {
					a--
				} else {
					b++
				}
			case up:
				a--
			default:
				b++
			}
			code = code || blocks[a].code || blocks[b].code
		}
		return slice(blocks[a].first, blocks[b].last)
	}

	// ---- fenced code block ----
	if bk.code {
		if blen[best] <= codeCap {
			return grow(best)
		}
		closeAt, ok := fenceClose[best]
		if !ok {
			closeAt = -1
		}
		open := bk.first
		innerA := open + 1
		innerB := bk.last
		if closeAt >= 0 {
			innerB = closeAt - 1
		}
		total := innerB - innerA + 1
		openText := slice(open, open)
		var closeText string
		if closeAt >= 0 {
			closeText = slice(closeAt, closeAt)
		} else {
			f := string(rune(fenceOf(open)))
			closeText = strings.Repeat(f, 3)
		}
		tot := strconv.Itoa(total)
		markerMax := len("\n[lines " + tot + "-" + tot + " of " + tot + "]")
		budget := codeCap - lb[open] - 1 - 1 - u16bytes(toU16(closeText)) - markerMax
		if total <= 0 {
			return clipLine(row, ls[open], le[bk.last], -1, codeCap)
		}
		i, j, ok := lineWindow(innerA, innerB, budget)
		if !ok {
			anchor := bestLine(innerA, innerB)
			body := clipLine(row, ls[anchor], le[anchor], firstHit(anchor), max(0, budget))
			n := strconv.Itoa(anchor - innerA + 1)
			return openText + "\n" + body + "\n" + closeText + "\n[lines " + n + "-" + n + " of " + tot + "]"
		}
		return openText + "\n" + slice(i, j) + "\n" + closeText + "\n[lines " + strconv.Itoa(i-innerA+1) + "-" + strconv.Itoa(j-innerA+1) + " of " + tot + "]"
	}

	// ---- prose ----
	if blen[best] <= maxBytes {
		return grow(best)
	}
	if i, j, ok := lineWindow(bk.first, bk.last, maxBytes); ok {
		return slice(i, j)
	}
	anchor := bestLine(bk.first, bk.last)
	return clipLine(row, ls[anchor], le[anchor], firstHit(anchor), maxBytes)
}

// clipLine cuts one over-budget line [s, e): it starts up to a quarter budget
// before the hit (at a space when one is there), takes whole code points and
// ends at the last space in the back half when one is there.
func clipLine(row u16, s, e, hit, budget int) string {
	if budget <= 0 {
		return ""
	}
	start := s
	if hit > s {
		start = max(s, hit-(budget>>2))
		if start > s {
			sp := indexU16(row, u16{' '}, start)
			if sp >= 0 && sp < hit {
				start = sp + 1
			}
		}
	}
	if start > s && start < len(row) && row[start] >= 0xdc00 && row[start] <= 0xdfff {
		start++
	}
	used, end := 0, start
	for end < e {
		c := row[end]
		pair := c >= 0xd800 && c <= 0xdbff && end+1 < e
		n := 3
		switch {
		case c < 0x80:
			n = 1
		case c < 0x800:
			n = 2
		case pair:
			n = 4
		}
		if used+n > budget {
			break
		}
		used += n
		if pair {
			end += 2
		} else {
			end++
		}
	}
	if end < e {
		sp := lastIndexU16(row, ' ', end-1)
		if sp > start && sp-start >= (end-start)>>1 {
			end = sp
		}
	}
	return string(utf16.Decode(row[start:end]))
}

// Snippet is v2's highlight: a contiguous block of body chosen by the query's
// terms and grown to whole neighbour blocks within maxBytes (a fenced block may
// reach 2048 B). Stopwords do not steer the window unless the query is only
// stopwords.
func Snippet(body, query string, maxBytes int) string {
	return highlight(body, query, maxBytes, nil)
}

func highlight(body, query string, maxBytes int, match tokenMatch) string {
	words := blankTokens(query)
	var kept []string
	for _, w := range words {
		if !v2Stopwords[strings.ToLower(w)] {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		kept = words
	}
	return buildSnippet(body, snippetTerms(kept), maxBytes, snippetCodeMaxBytes, match)
}
