package capture

import (
	"testing"

	"github.com/lang315/context-mode-go/internal/store"
)

func TestDecisionEvents(t *testing.T) {
	cases := []struct{ name, input, resp, want string }{
		{"CC object response", `{"questions":[{"question":"Which DB?","options":[]}]}`,
			`{"questions":[],"answers":{"Which DB?":"SQLite"}}`, "Q: Which DB? → A: SQLite"},
		{"string response", `{"questions":[{"question":"Which DB?"}]}`,
			`"{\"answers\":{\"Which DB?\":\"SQLite\"}}"`, "Q: Which DB? → A: SQLite"},
		{"multi-select keeps strings", `{"questions":[{"question":"Pick?"}]}`,
			`{"answers":{"Pick?":["a",1,"b"]}}`, "Q: Pick? → A: a | b"},
		{"fallback joins non-empty answers", `{"questions":[{"question":"Q1"}]}`,
			`{"answers":{"other":"x","empty":"","list":["y"]}}`, "Q: Q1 → A: x | y"},
		{"answers array", `{"questions":[{"question":"Q1"}]}`,
			`{"answers":["x",["y","z"]]}`, "Q: Q1 → A: x | y | z"},
		// PR 4 spec §6: no answer, no event.
		{"non-JSON response", `{"questions":[{"question":"Q"}]}`, `"not json"`, ""},
		{"no questions", `{}`, `{"answers":{"a":"b"}}`, ""},
		{"question not an object", `{"questions":["Q"]}`, `{"answers":{"a":"b"}}`, ""},
	}
	for _, c := range cases {
		got := decisionEvents(newCall(t, "AskUserQuestion", c.input, c.resp))
		var want []store.Event
		if c.want != "" {
			want = []store.Event{ev("decision_question", "decision", 2, c.want)}
		}
		checkEvents(t, c.name, got, want)
	}
	checkEvents(t, "other tool", decisionEvents(newCall(t, "Bash", `{}`, `"x"`)), nil)
}

func decisions(data ...string) []store.Event {
	var out []store.Event
	for _, d := range data {
		out = append(out, ev("decision_question", "decision", 2, d))
	}
	return out
}

// PR 4 spec §6: one event per question with a non-empty answer, in order.
func TestDecisionEveryQuestion(t *testing.T) {
	got := decisionEvents(newCall(t, "AskUserQuestion",
		`{"questions":[{"question":"A?"},{"question":"B?"},{"question":"C?"}]}`,
		`{"answers":{"A?":"x","B?":"","C?":"y, z"}}`))
	checkEvents(t, "three questions", got, decisions("Q: A? → A: x", "Q: C? → A: y, z"))
}

// Plan decision 1: with two or more questions only answers[question] counts.
func TestDecisionMultiMissingKey(t *testing.T) {
	got := decisionEvents(newCall(t, "AskUserQuestion",
		`{"questions":[{"question":"A?"},{"question":"B?"}]}`, `{"answers":{"A?":"x"}}`))
	checkEvents(t, "missing key", got, decisions("Q: A? → A: x"))
}

// One question keeps the "all answers joined" fallback.
func TestDecisionSingleFallback(t *testing.T) {
	got := decisionEvents(newCall(t, "AskUserQuestion",
		`{"questions":[{"question":"Q1"}]}`, `{"answers":{"other":"x","empty":"","list":["y"]}}`))
	checkEvents(t, "fallback join", got, decisions("Q: Q1 → A: x | y"))
}

func TestDecisionNoAnswer(t *testing.T) {
	if got := decisionEvents(newCall(t, "AskUserQuestion", `{"questions":[{"question":"Q"}]}`, `"not json"`)); len(got) != 0 {
		t.Fatalf("non-JSON: %+v", got)
	}
	if got := decisionEvents(newCall(t, "AskUserQuestion", `{}`, `{"answers":{"a":"b"}}`)); len(got) != 0 {
		t.Fatalf("no questions: %+v", got)
	}
}
