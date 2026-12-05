package mcpserver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/state"
	"github.com/lang315/context-mode-go/internal/store"
)

// resumeBlock is ctx_resume's block for session sid of the harness project.
func resumeBlock(t *testing.T, h *harness, sid string) string {
	t.Helper()
	in, err := h.Deps.Store.StateInput(h.Deps.Cfg.ProjectKey, sid)
	if err != nil {
		t.Fatal(err)
	}
	return state.Render(in, "", state.CmgoMoreTail)
}

func wantResume(t *testing.T, h *harness, args, want string, wantErr bool) {
	t.Helper()
	if out, isErr := h.call("ctx_resume", args); out != want || isErr != wantErr {
		t.Errorf("%s: isError=%v\n%s\nwant isError=%v\n%s", args, isErr, out, wantErr, want)
	}
}

func prompt(data string) store.Event {
	return store.Event{Type: "user_prompt", Category: "prompt", Priority: 1, Data: data}
}

func TestResumeBlock(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", prompt("fix the login bug"), store.Event{Type: "file_edit", Category: "file", Priority: 1, Data: "/p/a.go"})
	want := resumeBlock(t, h, "s1")
	if !strings.Contains(want, "\nnow: fix the login bug\n") || !strings.Contains(want, "more: ctx_search(") {
		t.Fatalf("block:\n%s", want)
	}
	wantResume(t, h, `{}`, want, false)
}

func TestResumeSessionArg(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", prompt("mine"))
	h.events("s2", "", prompt("theirs"))
	wantResume(t, h, `{"session":"s2"}`, resumeBlock(t, h, "s2"), false)
	wantResume(t, h, `{"session":"  "}`, resumeBlock(t, h, "s1"), false)
}

func TestResumeSeq(t *testing.T) {
	h := searchHarness(t)
	big := strings.Repeat("z", store.MaxEventData)
	h.events("s1", "", prompt(big))
	evs, err := h.Deps.Store.SessionEventsForSearch(h.Deps.Cfg.ProjectKey, "s1", "", "", 1)
	if err != nil || len(evs) != 1 {
		t.Fatal(evs, err)
	}
	out, isErr := h.call("ctx_resume", `{"seq":`+strconv.FormatInt(evs[0].ID, 10)+`}`)
	if isErr || out != big {
		t.Fatalf("seq: isErr %v, %d B", isErr, len(out))
	}
	wantResume(t, h, `{"seq":999}`, "ctx_resume: no row at seq 999 for this session.", true)
}

// Review Focus 5: a session and an id that exist only in another project.
func TestResumeOtherProject(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "/other/project", prompt("not mine"))
	evs, err := h.Deps.Store.SessionEventsForSearch("/other/project", "s1", "", "", 1)
	if err != nil || len(evs) != 1 {
		t.Fatal(evs, err)
	}
	wantResume(t, h, `{}`, "ctx_resume: no journal rows for this session yet.", false)
	wantResume(t, h, `{"seq":`+strconv.FormatInt(evs[0].ID, 10)+`}`, "ctx_resume: no row at seq "+strconv.FormatInt(evs[0].ID, 10)+" for this session.", true)
}

func TestResumeNoSession(t *testing.T) {
	h := searchHarness(t)
	h.Deps.Session = func() string { return "" }
	wantResume(t, h, `{}`, "ctx_resume: no session id — pass session or call from an active session.", true)
}

func TestResumeEmpty(t *testing.T) {
	h := searchHarness(t)
	wantResume(t, h, `{}`, "ctx_resume: no journal rows for this session yet.", false)
}

func TestResumeArgs(t *testing.T) {
	h := searchHarness(t)
	for _, in := range []string{`{"seq":0}`, `{"seq":1.5}`, `{"nope":1}`} {
		out, isErr := h.call("ctx_resume", in)
		if !isErr || !strings.HasPrefix(out, "ctx_resume: ") || !strings.Contains(out, "Correct call: ctx_resume(") {
			t.Errorf("%s: isErr %v %q", in, isErr, out)
		}
	}
}
