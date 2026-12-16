package store

import (
	"strings"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// v2Stopwords is STOPWORDS of v2 (U:store/fts.ts:229-236): words that carry no
// search signal. A query made only of them keeps all its words.
var v2Stopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range []string{
		"a", "an", "the", "and", "or", "of", "to", "in", "on", "at", "by", "is", "be", "it", "as", "do", "i",
		"for", "are", "but", "not", "you", "all", "can", "had", "her", "was", "one", "our", "out", "has", "his",
		"how", "its", "may", "who", "did", "get", "got", "let", "she", "too", "will", "with", "this", "that",
		"from", "they", "been", "have", "some", "them", "than", "each", "into", "your", "could", "would",
		"about", "which", "their", "there", "other", "should", "also", "very", "when", "what", "then", "these",
		"those", "being", "does", "both", "while", "where", "here", "were", "much", "any", "my", "me", "we",
	} {
		m[w] = true
	}
	return m
}()

// matchSet is what one query asks of FTS5: Porter is the OR form of the
// prefix terms, All the AND form, Trigram the substring form. All three are
// "" for a query with no words.
type matchSet struct{ Porter, All, Trigram string }

// blankTokens splits q on NUL and JS whitespace (U:store/words.ts blankTokens).
func blankTokens(q string) []string {
	return strings.FieldsFunc(q, func(r rune) bool { return r == 0 || hookio.IsJSSpace(r) })
}

// searchTerms is v2's searchTerms: each distinct word as a quoted prefix term
// ("w"*, with " doubled), stopwords dropped unless every word is one.
func searchTerms(q string) []string {
	var all []string
	seen := map[string]bool{}
	for _, w := range blankTokens(q) {
		t := `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
		if !seen[t] {
			seen[t] = true
			all = append(all, t)
		}
	}
	var kept []string
	for _, t := range all {
		if !v2Stopwords[strings.ToLower(t[1:len(t)-2])] {
			kept = append(kept, t)
		}
	}
	if len(kept) > 0 {
		return kept
	}
	return all
}

// trigramMatch is v2's trigramMatch: each word of 3 or more code points
// (stopwords out unless all are), plus the whole query when it has several
// words, as quoted substrings joined by OR. "" when there is none.
func trigramMatch(q string) string {
	words := blankTokens(q)
	var kept []string
	for _, w := range words {
		if !v2Stopwords[strings.ToLower(w)] {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		kept = words
	}
	var parts []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			parts = append(parts, p)
		}
	}
	for _, w := range kept {
		if utf8.RuneCountInString(w) >= 3 {
			add(w)
		}
	}
	if whole := strings.Join(words, " "); len(words) > 1 && utf8.RuneCountInString(whole) >= 3 {
		add(whole)
	}
	for i, p := range parts {
		parts[i] = `"` + strings.ReplaceAll(p, `"`, `""`) + `"`
	}
	return strings.Join(parts, " OR ")
}

// buildMatch is the match strings v2's ftsQuery builds for q.
func buildMatch(q string) matchSet {
	terms := searchTerms(q)
	if len(terms) == 0 {
		return matchSet{}
	}
	return matchSet{
		Porter:  strings.Join(terms, " OR "),
		All:     strings.Join(terms, " "),
		Trigram: trigramMatch(q),
	}
}
