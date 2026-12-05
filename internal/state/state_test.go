package state

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func ev(id int64, typ, data string) Event { return Event{ID: id, Type: typ, Data: data} }

func TestRenderLines(t *testing.T) {
	in := Input{
		Session: "s1",
		Upto:    9,
		Events: []Event{
			ev(1, "user_prompt", "first"),
			ev(2, "file_edit", "a.go"),
			ev(3, "error_tool", "exit status 1"),
			ev(4, "file_write", "a.go"),
			ev(5, "decision_question", "Q: db? → A: SQLite"),
			ev(9, "user_prompt", "fix it"),
		},
		Sources: []Source{{ID: 71, Label: "bash:Run tests#tu1"}},
	}
	want := strings.Join([]string{
		`<context_mode_state session="s1" upto="9">`,
		"now: fix it",
		"error #3: exit status 1",
		"edited a.go x2",
		"decided #5: Q: db? → A: SQLite",
		"asked #1: first",
		"source s1z: bash:Run tests#tu1",
		"more: ctx_search(queries:[]" + CmgoMoreTail + ")",
		"</context_mode_state>",
	}, "\n")
	if got := Render(in, "", CmgoMoreTail); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRenderErrorKey(t *testing.T) {
	in := Input{Session: "s1", Upto: 4, Events: []Event{ev(1, "error_tool", "boom\nA"), ev(4, "error_tool", "boom\nB")}}
	got := Render(in, "", CmgoMoreTail)
	if strings.Count(got, "error #") != 1 || !strings.Contains(got, "\nerror #4: boom\n") {
		t.Fatalf("got\n%s", got)
	}
	cs := candidates(in)
	if len(cs.rest) != 1 || cs.rest[0].count != 2 || score(cs.rest[0]) != 900*2 {
		t.Fatalf("candidates %+v", cs.rest)
	}
}

func TestRenderDecisionKey(t *testing.T) {
	in := Input{Session: "s1", Upto: 8, Events: []Event{
		ev(2, "decision_question", "Q: db? → A: SQLite"),
		ev(6, "decision_question", "Q: db? → A: PG"),
		ev(7, "decision_question", "answer: x"),
		ev(8, "decision_question", "answer: x"),
	}}
	got := Render(in, "", CmgoMoreTail)
	if strings.Count(got, "decided #") != 2 || !strings.Contains(got, "\ndecided #6: Q: db? → A: PG\n") || !strings.Contains(got, "\ndecided #8: answer: x\n") {
		t.Fatalf("got\n%s", got)
	}
}

func TestRenderSkipsPromptDecision(t *testing.T) {
	in := Input{Session: "s1", Upto: 1, Events: []Event{ev(1, "decision", "let's use sqlite")}}
	if got := Render(in, "", CmgoMoreTail); strings.Contains(got, "sqlite") {
		t.Fatalf("got\n%s", got)
	}
}

func TestRenderEmptyData(t *testing.T) {
	in := Input{Session: "s1", Upto: 3, Events: []Event{ev(1, "file_edit", ""), ev(2, "error_tool", ""), ev(3, "user_prompt", "")}}
	got := Render(in, "", CmgoMoreTail)
	if n := strings.Count(got, "\n"); n != 2 {
		t.Fatalf("want open, more and close lines only, got\n%s", got)
	}
}

func TestRenderPointer(t *testing.T) {
	long := "now: " + strings.Repeat("x", 636) // 641 B
	in := Input{Session: "s1", Upto: 7, Events: []Event{ev(7, "user_prompt", long[len("now: "):])}}
	got := Render(in, "mcp__cmgo__", CmgoMoreTail)
	if !strings.Contains(got, "\n#7 (641 B) mcp__cmgo__ctx_resume(seq:7)\n") {
		t.Fatalf("got\n%s", got)
	}
	in.Events[0].Data = strings.Repeat("x", 635) // 640 B
	if got := Render(in, "mcp__cmgo__", CmgoMoreTail); !strings.Contains(got, "\nnow: "+strings.Repeat("x", 635)+"\n") {
		t.Fatalf("640 B line not whole:\n%s", got)
	}
}

func TestRenderSkippedLetsSmallerIn(t *testing.T) {
	// Three 600 B decisions and seven 95 B edits; budget 1912 B. Picks by
	// ratio (ties to the higher id): four edits, d3, an edit, d2, an edit,
	// then d1 does not fit and is skipped, and the last edit (ratio 0.49,
	// below d1's 0.57) is still taken after it.
	var evs []Event
	for i := int64(1); i <= 3; i++ {
		head := fmt.Sprintf("Q: k%d? → A: ", i)
		evs = append(evs, ev(i, "decision_question", head+strings.Repeat("a", 600-len(fmt.Sprintf("decided #%d: ", i))-len(head))))
	}
	for i := int64(4); i <= 10; i++ {
		p := fmt.Sprintf("p%02d/", i)
		evs = append(evs, ev(i, "file_edit", p+strings.Repeat("f", 85-len(p)))) // "edited <85 B> x1" = 95 B
	}
	evs = append(evs, ev(11, "user_prompt", "go"))
	got := Render(Input{Session: "s1", Upto: 11, Events: evs}, "", CmgoMoreTail)
	if strings.Count(got, "\ndecided #") != 2 || strings.Contains(got, "decided #1") || strings.Count(got, "\nedited ") != 7 {
		t.Fatalf("got\n%s", got)
	}
	if !strings.Contains(got, `queries:["k1?"]`) {
		t.Fatalf("skipped decision not in more:\n%s", got)
	}
}

func TestRenderMoreQueries(t *testing.T) {
	// Six 560 B decisions: three fit, the three skipped ones (ids 1-3, ties
	// go to the higher id) name their keys in more:, in id order.
	var evs []Event
	for i := int64(1); i <= 6; i++ {
		head := fmt.Sprintf("Q: k%d? → A: ", i)
		evs = append(evs, ev(i, "decision_question", head+strings.Repeat("a", 560-len(fmt.Sprintf("decided #%d: ", i))-len(head))))
	}
	evs = append(evs, ev(7, "user_prompt", "go"))
	got := Render(Input{Session: "s1", Upto: 7, Events: evs}, "", CmgoMoreTail)
	if !strings.Contains(got, "\nmore: ctx_search(queries:[\"k1?\",\"k2?\",\"k3?\"]"+CmgoMoreTail+")\n") || len(got) > Budget {
		t.Fatalf("got\n%s", got)
	}
	// A query two skipped lines share is listed once (an edit path that is
	// also a decision's question); lines with no query add nothing.
	skipped := []cand{{id: 5, query: "b.go"}, {id: 2, query: "a.go"}, {id: 3}, {id: 4, query: "a.go"}}
	if q := pickQueries(skipped, 1000, "", CmgoMoreTail); strings.Join(q, ",") != "a.go,b.go" {
		t.Fatalf("queries %q", q)
	}
	// Step 7 stops at the first query that does not fit, though a later one would.
	skipped = []cand{{id: 1, query: strings.Repeat("q", 50)}, {id: 2, query: "k?"}}
	if q := pickQueries(skipped, 20, "", CmgoMoreTail); len(q) != 0 {
		t.Fatalf("queries %q", q)
	}
}

func mixed1000() Input {
	in := Input{Session: "s1", Upto: 1000}
	types := []string{"user_prompt", "error_tool", "file_edit", "file_write", "decision_question", "decision", "session_start"}
	for i := int64(1); i <= 1000; i++ {
		typ := types[i%int64(len(types))]
		data := fmt.Sprintf("item %d %s", i, strings.Repeat("long data ", int(i%90)))
		if typ == "decision_question" {
			data = fmt.Sprintf("Q: question %d? → A: %s", i%50, strings.Repeat("answer ", int(i%120)))
		}
		in.Events = append(in.Events, ev(i, typ, data))
	}
	for i := int64(1); i <= 85; i++ {
		in.Sources = append(in.Sources, Source{ID: i, Label: fmt.Sprintf("bash:run step %d#toolu_%d", i, i)})
	}
	return in
}

func TestRenderBudget1000(t *testing.T) {
	in := mixed1000()
	for _, p := range []string{"", "mcp__cmgo__"} {
		if got := Render(in, p, CmgoMoreTail); len(got) > Budget {
			t.Fatalf("prefix %q: %d B", p, len(got))
		}
	}
}

func TestRenderAllPointers(t *testing.T) {
	in := Input{Session: "s1", Upto: 1000}
	for i := int64(1); i <= 1000; i++ {
		in.Events = append(in.Events, ev(i, "user_prompt", strings.Repeat("p", 700)))
	}
	ptr := regexp.MustCompile(`^#\d+ \(\d+ B\) (mcp__cmgo__)?ctx_resume\(seq:\d+\)$`)
	for _, p := range []string{"", "mcp__cmgo__"} {
		got := Render(in, p, CmgoMoreTail)
		if len(got) > Budget {
			t.Fatalf("prefix %q: %d B", p, len(got))
		}
		lines := strings.Split(got, "\n")
		body := lines[1 : len(lines)-2]
		if len(body) < 2 {
			t.Fatalf("prefix %q: %d body lines", p, len(body))
		}
		for _, l := range body {
			if !ptr.MatchString(l) {
				t.Fatalf("prefix %q: not a pointer: %q", p, l)
			}
		}
	}
}

func TestRenderFirstLine(t *testing.T) {
	in := Input{Session: "s1", Upto: 1, Events: []Event{ev(1, "user_prompt", "\n\n  lead\r x\nsecond")}}
	if got := Render(in, "", CmgoMoreTail); !strings.Contains(got, "\nnow:   lead  x\n") {
		t.Fatalf("got\n%s", got)
	}
}

func TestEmpty(t *testing.T) {
	if !(Input{Session: "s1"}).Empty() || (Input{Upto: 1}).Empty() || (Input{Sources: []Source{{ID: 1}}}).Empty() {
		t.Fatal("Empty")
	}
}

// Spec §3.2 erratum: a source line is never a pointer; a long one is shown
// whole when it fits and skipped otherwise.
func TestRenderSourceNotPointer(t *testing.T) {
	label := strings.Repeat("l", 700)
	in := Input{Session: "s1", Sources: []Source{{ID: 1, Label: label}}}
	got := Render(in, "mcp__cmgo__", CmgoMoreTail)
	if !strings.Contains(got, "\nsource s1: "+label+"\n") || strings.Contains(got, "ctx_resume") {
		t.Fatalf("700 B label:\n%s", got)
	}
	in.Sources[0].Label = strings.Repeat("l", 2000)
	got = Render(in, "mcp__cmgo__", CmgoMoreTail)
	if strings.Contains(got, "source s1") || strings.Contains(got, "ctx_resume") || len(got) > Budget {
		t.Fatalf("2,000 B label:\n%s", got)
	}
}

// Spec §3.2: the total cap keeps exactly 340 candidates, the pinned now line
// included, even when a source id equals an event id (separate sequences).
func TestRenderTotalCap(t *testing.T) {
	in := Input{Session: "s1", Upto: 340}
	for i := int64(1); i <= 85; i++ {
		in.Events = append(in.Events,
			ev(i, "error_tool", fmt.Sprintf("err %d", i)),
			ev(85+i, "file_edit", fmt.Sprintf("f%d.go", i)),
			ev(170+i, "decision_question", fmt.Sprintf("Q: q%d? → A: a", i)))
		in.Sources = append(in.Sources, Source{ID: i, Label: fmt.Sprintf("src %d", i)}) // ids 1-85, as the errors
	}
	for i := int64(256); i <= 340; i++ { // 84 asked lines and the now line: 425 in all, so 85 go
		in.Events = append(in.Events, ev(i, "user_prompt", fmt.Sprintf("ask %d", i)))
	}
	slices.SortFunc(in.Events, func(a, b Event) int { return int(a.ID - b.ID) })
	cs := candidates(in)
	if cs.now == nil || len(cs.rest)+1 != maxTotal {
		t.Fatalf("%d candidates kept, want %d", len(cs.rest)+1, maxTotal)
	}
	if got := Render(in, "", CmgoMoreTail); len(got) > Budget {
		t.Fatalf("%d B", len(got))
	}
}
