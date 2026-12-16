package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/state"
)

func indexIn(t *testing.T, s *Store, project, session, label string) int64 {
	t.Helper()
	r, err := s.Index(Key{Project: project, Worktree: project, Session: session}, label, []Chunk{{Title: "t", Content: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	return r.SourceID
}

func TestStateInputFilters(t *testing.T) {
	s := openTest(t)
	insertTestEvents(t, s, "s1", "/p",
		Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "p-mine"},
		Event{Type: "file_read", Category: "file", Priority: 1, Data: "read.go"},
		Event{Type: "file_edit", Category: "file", Priority: 1, Data: "a.go"},
		Event{Type: "error_tool", Category: "error", Priority: 2, Data: "boom"},
		Event{Type: "file_write", Category: "file", Priority: 1, Data: "b.go"},
		Event{Type: "decision_question", Category: "decision", Priority: 2, Data: "Q: x? → A: y"},
	)
	insertTestEvents(t, s, "s1", "/q", Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "p-other-project"})
	insertTestEvents(t, s, "s2", "/p", Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "p-other-session"})
	insertTestEvents(t, s, "s1", "/p", Event{Type: "session_start", Category: "session", Priority: 3, Data: "compact"})
	mine := indexIn(t, s, "/p", "s1", "docs-mine")
	indexIn(t, s, "/q", "s1", "docs-other-project")
	indexIn(t, s, "/p", "s2", "docs-other-session")

	in, err := s.StateInput("/p", "s1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range in.Events {
		got = append(got, e.Type+"="+e.Data)
	}
	want := "user_prompt=p-mine|file_edit=a.go|error_tool=boom|file_write=b.go|decision_question=Q: x? → A: y"
	if strings.Join(got, "|") != want {
		t.Fatalf("events %q", got)
	}
	evs, _ := s.SessionEvents("s1")
	var maxID int64
	for _, e := range evs {
		if e.Project == "/p" {
			maxID = max(maxID, e.ID)
		}
	}
	if in.Session != "s1" || in.Upto != maxID || evs[len(evs)-1].Type != "session_start" {
		t.Fatalf("session %q upto %d, want %d (the session_start row)", in.Session, in.Upto, maxID)
	}
	if len(in.Sources) != 1 || in.Sources[0] != (state.Source{ID: mine, Label: "docs-mine"}) {
		t.Fatalf("sources %+v", in.Sources)
	}

	none, err := s.StateInput("/p", "nope")
	if err != nil || !none.Empty() || none.Session != "nope" {
		t.Fatalf("unknown session: %+v %v", none, err)
	}
}

func TestStateInputSources85(t *testing.T) {
	s := openTest(t)
	var ids []int64
	for i := range 90 {
		ids = append(ids, indexIn(t, s, "/p", "s1", fmt.Sprintf("src-%02d", i)))
	}
	in, err := s.StateInput("/p", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Sources) != 85 || in.Sources[0].ID != ids[5] || in.Sources[84].ID != ids[89] {
		t.Fatalf("%d sources, first %+v", len(in.Sources), in.Sources[0])
	}
	for i := 1; i < len(in.Sources); i++ {
		if in.Sources[i].ID <= in.Sources[i-1].ID {
			t.Fatalf("not in id order at %d", i)
		}
	}
}

func TestEventData(t *testing.T) {
	s := openTest(t)
	big := strings.Repeat("x", MaxEventData)
	insertTestEvents(t, s, "s1", "/p", Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: big})
	insertTestEvents(t, s, "s2", "/p", Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "other session"})
	insertTestEvents(t, s, "s1", "/q", Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: "other project"})
	evs, _ := s.SessionEvents("s1")
	s2, _ := s.SessionEvents("s2")
	var mine, otherProject int64
	for _, e := range evs {
		if e.Project == "/p" {
			mine = e.ID
		} else {
			otherProject = e.ID
		}
	}
	if d, ok, err := s.EventData("/p", "s1", mine); err != nil || !ok || d != big {
		t.Fatalf("hit: ok %v err %v len %d", ok, err, len(d))
	}
	if _, ok, err := s.EventData("/p", "s1", s2[0].ID); err != nil || ok {
		t.Fatalf("other session: ok %v err %v", ok, err)
	}
	if _, ok, err := s.EventData("/p", "s1", otherProject); err != nil || ok {
		t.Fatalf("other project: ok %v err %v", ok, err)
	}
}

func TestSessionEventsForSearchSession(t *testing.T) {
	s := openTest(t)
	insertTestEvents(t, s, "s1", "/p", Event{Type: "t", Category: "x", Priority: 2, Data: "boom one"})
	insertTestEvents(t, s, "s2", "/p", Event{Type: "t", Category: "x", Priority: 2, Data: "boom two"})
	evs, err := s.SessionEventsForSearch("/p", "s1", "boom", "", 10)
	if err != nil || eventData(evs) != "boom one" {
		t.Fatalf("s1: %q %v", eventData(evs), err)
	}
	if evs, err := s.SessionEventsForSearch("/p", "nope", "boom", "", 10); err != nil || len(evs) != 0 {
		t.Fatalf("unknown session: %q %v", eventData(evs), err)
	}
	if evs, err := s.SessionEventsForSearch("/p", "", "boom", "", 10); err != nil || eventData(evs) != "boom two|boom one" {
		t.Fatalf("all sessions: %q %v", eventData(evs), err)
	}
}

// Subagent compactions share the parent's session id; the state block lists
// the 85 newest main-session sources only (subagent-compact spec §4).
func TestStateInputSkipsAgentSources(t *testing.T) {
	s := openTest(t)
	var ids []int64
	for i := range 90 {
		ids = append(ids, indexIn(t, s, "/p", "s1", fmt.Sprintf("src-%02d", i)))
	}
	for i := range 10 {
		if _, err := s.IndexBashOutput(Key{Project: "/p", Worktree: "/p", Session: "s1"}, fmt.Sprintf("bash:x#%d", i), "raw", []Chunk{{Content: "raw"}}, 1, 1, "Explore"); err != nil {
			t.Fatal(err)
		}
	}
	in, err := s.StateInput("/p", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Sources) != 85 {
		t.Fatalf("%d sources", len(in.Sources))
	}
	for i, r := range in.Sources {
		if r.ID != ids[5+i] {
			t.Fatalf("source %d is %+v, want id %d", i, r, ids[5+i])
		}
	}
}
