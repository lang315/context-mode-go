package mcpserver

import (
	"slices"
	"strings"
)

// span is one chunk's shown text with its rowid. cut is true when the chunk
// does not end in "\n": ChunkSpans cut a long line there, and the chunk with
// the next rowid continues it.
type span struct {
	id   int64
	text string
	cut  bool
}

// joinSpans joins spans with "\n", except that a span cut inside a line is
// glued to the span with the next rowid when both are present, so a long line
// comes back as it was. Spans keep the order of their first member.
func joinSpans(spans []span) string {
	order := make([]int, len(spans))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return int(spans[a].id - spans[b].id) })
	type group struct {
		first int // smallest index in spans
		text  strings.Builder
	}
	var groups []*group
	for n, i := range order {
		if n > 0 && spans[order[n-1]].cut && spans[order[n-1]].id+1 == spans[i].id {
			g := groups[len(groups)-1]
			g.first = min(g.first, i)
			g.text.WriteString(spans[i].text)
			continue
		}
		g := &group{first: i}
		g.text.WriteString(spans[i].text)
		groups = append(groups, g)
	}
	slices.SortStableFunc(groups, func(a, b *group) int { return a.first - b.first })
	parts := make([]string, len(groups))
	for i, g := range groups {
		parts[i] = g.text.String()
	}
	return strings.Join(parts, "\n")
}
