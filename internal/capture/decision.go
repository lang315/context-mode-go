package capture

import (
	"encoding/json"
	"strings"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/store"
)

// decisionEvents is v2's rule 1 (PR 4 spec §6): one decision_question event
// per question of tool_input.questions, in order, whose answer is not empty.
// With one question its answer is answerText (with the joined fallback);
// with more, only answers[question] counts, so unmatched questions do not all
// get the same joined answer (PR 4 plan decision 1).
func decisionEvents(c call) []store.Event {
	if c.tool != "AskUserQuestion" {
		return nil
	}
	var questions []string
	if raw, ok := c.input.Get("questions"); ok {
		var qs []json.RawMessage
		if json.Unmarshal(raw, &qs) == nil {
			for _, raw := range qs {
				if q, err := hookio.ParseObject(raw); err == nil {
					questions = append(questions, inputString(q, "question", ""))
				}
			}
		}
	}
	var out []store.Event
	for _, q := range questions {
		if q == "" {
			continue
		}
		answer := ""
		if len(questions) == 1 {
			answer = answerText(c.resp, q)
		} else {
			answer = answerFor(c.resp, q)
		}
		if answer != "" {
			out = append(out, ev("decision_question", "decision", 2, "Q: "+q+" → A: "+answer))
		}
	}
	return out
}

// answerFor is answers[question] only, "" when the response has no such key.
func answerFor(resp, question string) string {
	top, err := hookio.ParseObject([]byte(resp))
	if err != nil {
		return ""
	}
	answers, ok := top.Object("answers")
	if !ok {
		return ""
	}
	v, ok := answers.Get(question)
	if !ok {
		return ""
	}
	return answerValue(v)
}

// answerText is the answer to question, else every non-empty answer joined
// with " | ". A response that is not JSON gives "".
// shortcut: Object.values puts integer-like keys first; insertion order is used. Upgrade if answers get numeric keys.
func answerText(resp, question string) string {
	top, err := hookio.ParseObject([]byte(resp))
	if err != nil {
		return ""
	}
	raw, ok := top.Get("answers")
	if !ok {
		return ""
	}
	var values []json.RawMessage
	if answers, ok := top.Object("answers"); ok {
		if v, ok := answers.Get(question); ok && question != "" {
			if s := answerValue(v); s != "" {
				return s
			}
		}
		for _, k := range answers.Keys() {
			v, _ := answers.Get(k)
			values = append(values, v)
		}
	} else if json.Unmarshal(raw, &values) != nil {
		return "" // a string or number has no answers
	}
	var out []string
	for _, v := range values {
		if s := answerValue(v); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " | ")
}

// answerValue is toAnswerText: a string, or the strings of an array joined.
func answerValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var out []string
	for _, it := range items {
		if json.Unmarshal(it, &s) == nil {
			out = append(out, s)
		}
	}
	return strings.Join(out, " | ")
}
