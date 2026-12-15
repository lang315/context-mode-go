package store

import (
	"strings"
	"testing"
)

// put indexes one chunk under k and label and returns the source id.
func put(t *testing.T, s *Store, k Key, label string, contents ...string) int64 {
	t.Helper()
	var chunks []Chunk
	for _, c := range contents {
		chunks = append(chunks, Chunk{Title: label, Content: c})
	}
	r, err := s.Index(k, label, chunks)
	if err != nil {
		t.Fatal(err)
	}
	return r.SourceID
}

func labels(res []SearchResult) string {
	var out []string
	for _, r := range res {
		out = append(out, r.Source)
	}
	return strings.Join(out, ",")
}

func TestSearchScopes(t *testing.T) {
	s := openTest(t)
	put(t, s, Key{"/p", "/p", "s1"}, "A", "alpha one")
	put(t, s, Key{"/p", "/p/w", "s2"}, "B", "alpha two")
	put(t, s, Key{"/p", "/p", "s2"}, "C", "alpha three")
	put(t, s, Key{"/q", "/q", "s1"}, "Q", "alpha other project")
	k := Key{"/p", "/p", "s1"}
	for scope, want := range map[string]string{"session": "A", "worktree": "A,C", "project": "A,C,B"} {
		res, err := s.SearchWithFallback("alpha", SearchOpts{Project: k.Project, Worktree: k.Worktree, Session: k.Session, Scope: scope, Limit: 10})
		if err != nil || labels(res) != want {
			t.Errorf("scope %s: %q, %v; want %q", scope, labels(res), err, want)
		}
	}
	// An unknown session matches no session.
	res, err := s.SearchWithFallback("alpha", SearchOpts{Project: "/p", Worktree: "/p", Scope: "session", Limit: 10})
	if err != nil || len(res) != 0 {
		t.Errorf("empty session: %q, %v", labels(res), err)
	}
}

func TestSearchEmptyWorktreeMatches(t *testing.T) {
	s := openTest(t)
	id := put(t, s, Key{"/p", "/p", ""}, "old", "alpha")
	if _, err := s.db.Exec("UPDATE sources SET worktree = '' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	res, err := s.SearchWithFallback("alpha", SearchOpts{Project: "/p", Worktree: "/p/w", Scope: "worktree", Limit: 5})
	if err != nil || labels(res) != "old" {
		t.Fatalf("%q, %v", labels(res), err)
	}
}

func TestSearchOffset(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	for i := range 12 {
		put(t, s, k, "src"+strings.Repeat("x", i), "alpha number "+strings.Repeat("y", i))
	}
	seen := map[string]bool{}
	for _, c := range []struct{ offset, want int }{{0, 5}, {5, 5}, {10, 2}, {300, 0}} {
		res, err := s.SearchWithFallback("alpha", SearchOpts{Project: "/p", Worktree: "/p", Scope: "worktree", Limit: 5, Offset: c.offset})
		if err != nil || len(res) != c.want {
			t.Fatalf("offset %d: %d hits, %v; want %d", c.offset, len(res), err, c.want)
		}
		for _, r := range res {
			if seen[r.Source] {
				t.Errorf("offset %d: %s seen on an earlier page", c.offset, r.Source)
			}
			seen[r.Source] = true
		}
	}
	if len(seen) != 12 {
		t.Fatalf("%d distinct hits, want 12", len(seen))
	}
}

func TestSearchOrd(t *testing.T) {
	s := openTest(t)
	id := put(t, s, tk("/p"), "three", "one", "two", "alpha here")
	res, err := s.SearchWithFallback("alpha", SearchOpts{Project: "/p", Worktree: "/p", Scope: "worktree", Limit: 5})
	if err != nil || len(res) != 1 || res[0].Ord != 2 || res[0].SourceID != id {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestResolveSourceOrder(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	x1 := put(t, s, k, "x#1", "a")
	put(t, s, k, "x", "b")
	if p, err := s.ResolveSource(k, "worktree", "x", true); err != nil || p.Label != "x" || p.Via != "label" || !p.InScope {
		t.Errorf("exact: %+v, %v", p, err)
	}
	s2 := openTest(t)
	put(t, s2, k, "x#1", "a")
	put(t, s2, k, "x#2", "b")
	put(t, s2, k, "x#2#3", "c") // last # is not at len("x")
	if p, err := s2.ResolveSource(k, "worktree", "x", true); err != nil || p.Label != "x#2" || p.Via != "suffix" {
		t.Errorf("suffix: %+v, %v", p, err)
	}
	if p, err := s2.ResolveSource(k, "worktree", "x", false); err != nil || p.ID != 0 || p.Label != "x" || p.Via != "" {
		t.Errorf("no suffix: %+v, %v", p, err)
	}
	if p, err := s.ResolveSource(k, "worktree", SourceHandle(x1), true); err != nil || p.Label != "x#1" || p.Via != "handle" || p.ID != x1 {
		t.Errorf("handle: %+v, %v", p, err)
	}
}

func TestResolveSourceScopeFirst(t *testing.T) {
	s := openTest(t)
	older := put(t, s, Key{"/p", "/p", "s1"}, "d", "a")
	newer := put(t, s, Key{"/p", "/p/w", "s2"}, "d", "b")
	p, err := s.ResolveSource(Key{"/p", "/p", "s1"}, "session", "d", true)
	if err != nil || p.ID != older || !p.InScope {
		t.Fatalf("session scope: %+v, %v (newer %d)", p, err, newer)
	}
	put(t, s, Key{"/p", "/p/w", "s2"}, "elsewhere", "c")
	p, err = s.ResolveSource(Key{"/p", "/p", "s1"}, "worktree", "elsewhere", true)
	if err != nil || p.ID == 0 || p.InScope {
		t.Fatalf("other worktree: %+v, %v", p, err)
	}
	if p, err := s.ResolveSource(Key{"/p", "/p", "s1"}, "project", "elsewhere", true); err != nil || !p.InScope {
		t.Fatalf("project scope: %+v, %v", p, err)
	}
}

func TestResolveSourceCollision(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	one := put(t, s, k, "s2", "one")
	two := put(t, s, k, "docs", "two")
	p, err := s.ResolveSource(k, "worktree", "s2", true)
	if err != nil || p.ID != one || p.Via != "label" || p.Other == nil || p.Other.ID != two || p.Other.Label != "docs" {
		t.Fatalf("%+v %+v, %v", p, p.Other, err)
	}
}

func TestSourceCardAndText(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	r, err := s.Index(k, "spans", ChunkSpans("a\nb\n", ChunkMaxBytes))
	if err != nil {
		t.Fatal(err)
	}
	if c, err := s.SourceCard(r.SourceID); err != nil || c != (Card{Label: "spans", Chunks: 1, Bytes: 4, Kind: "content"}) {
		t.Errorf("spans card %+v, %v", c, err)
	}
	if c, _ := s.SourceCard(put(t, s, k, "https://x", "page")); c.Kind != "url" {
		t.Errorf("url kind %q", c.Kind)
	}
	raw := "line 1\n\n\nline 2   \n"
	id, err := s.IndexBashOutput(k, "bash:t1", raw, ChunkPlainText(raw, 20), 1, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.SourceCard(id); c.Bytes != int64(len(raw)) {
		t.Errorf("bash card %+v", c)
	}
	if txt, err := s.SourceText(id); err != nil || txt != raw {
		t.Errorf("bash text %q, %v", txt, err)
	}
	pt := ChunkPlainText("alpha\nbeta\ngamma\n", 1)
	r, err = s.Index(k, "plain", pt)
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for _, c := range pt {
		want.WriteString(c.Content)
	}
	if txt, err := s.SourceText(r.SourceID); err != nil || txt != want.String() {
		t.Errorf("plain text %q, %v; want %q", txt, err, want.String())
	}
}

func TestStoredSources(t *testing.T) {
	s := openTest(t)
	put(t, s, Key{"/p", "/p", ""}, "a", "x")
	put(t, s, Key{"/p", "/p", ""}, "b", "x")
	put(t, s, Key{"/p", "/p/w", ""}, "a", "x")
	put(t, s, Key{"/p", "/p", ""}, "c", "x")
	got, err := s.StoredSources(Key{Project: "/p"}, "project", 2)
	if err != nil || len(got) != 2 || got[0].Label != "c" || got[1].Label != "a" {
		t.Fatalf("%+v, %v", got, err)
	}
	if n, err := s.CountSources(Key{Project: "/p", Worktree: "/p"}, "worktree", "a"); err != nil || n != 1 {
		t.Fatalf("count a in worktree: %d, %v", n, err)
	}
	if n, err := s.CountSources(Key{Project: "/p"}, "project", ""); err != nil || n != 4 {
		t.Fatalf("count all: %d, %v", n, err)
	}
}

func TestPurgeSource(t *testing.T) {
	s := openTest(t)
	k := tk("/p")
	put(t, s, k, "s2", "one", "two")
	put(t, s, k, "docs", "three")
	if n, err := s.PurgeSource("/p", "s2"); err != nil || n != 3 {
		t.Fatalf("purge s2: %d, %v", n, err)
	}
	if n, err := s.PurgeSource("/p", "s9"); err != nil || n != 0 {
		t.Fatalf("purge s9: %d, %v", n, err)
	}
	if n, err := s.PurgeSource("/p", "s2"); err != nil || n != 2 {
		t.Fatalf("purge handle s2 (docs): %d, %v", n, err)
	}
	if n, _ := s.CountSources(Key{Project: "/p"}, "project", ""); n != 0 {
		t.Fatalf("%d sources left", n)
	}
}

// snapPair indexes label snap in worktrees /p (A, phase=OLD) and /p/wt2 (B,
// phase=NEW) of project /p (spec 7a §2).
func snapPair(t *testing.T, s *Store) (a, b int64) {
	t.Helper()
	a = put(t, s, tk("/p"), "snap", "SNAPSHOT phase=OLD")
	b = put(t, s, Key{Project: "/p", Worktree: "/p/wt2"}, "snap", "SNAPSHOT phase=NEW")
	return a, b
}

func TestSearchSourceID(t *testing.T) {
	s := openTest(t)
	a, b := snapPair(t, s)
	o := SearchOpts{Project: "/p", Scope: "project", Source: "snap", SourceExact: true, SourceID: a}
	res, err := s.SearchWithFallback("SNAPSHOT", o)
	if err != nil || len(res) != 1 || res[0].SourceID != a {
		t.Fatalf("by id A: %+v, %v", res, err)
	}
	o.SourceID = 0
	res, err = s.SearchWithFallback("SNAPSHOT", o)
	if err != nil || len(res) != 2 || res[0].SourceID+res[1].SourceID != a+b {
		t.Fatalf("by label: %+v, %v", res, err)
	}
}

func TestPurgeSourceHandle(t *testing.T) {
	s := openTest(t)
	a, b := snapPair(t, s)
	if n, err := s.PurgeSource("/p", SourceHandle(a)); err != nil || n != 2 {
		t.Fatalf("purge handle A: %d, %v", n, err)
	}
	if p, err := s.ResolveSource(Key{Project: "/p"}, "project", "snap", false); err != nil || p.ID != b {
		t.Fatalf("B after purge: %+v, %v", p, err)
	}

	s = openTest(t)
	snapPair(t, s)
	if n, err := s.PurgeSource("/p", "snap"); err != nil || n != 4 {
		t.Fatalf("purge label: %d, %v", n, err)
	}
}

// Guard: a handle text that is also a stored label is that label (the
// label wins), so A and B survive.
func TestPurgeSourceHandleVsLabel(t *testing.T) {
	s := openTest(t)
	a, b := snapPair(t, s)
	put(t, s, tk("/p"), SourceHandle(a), "x")
	if n, err := s.PurgeSource("/p", SourceHandle(a)); err != nil || n != 2 {
		t.Fatalf("purge label %s: %d, %v", SourceHandle(a), n, err)
	}
	if n, _ := s.CountSources(Key{Project: "/p"}, "project", "snap"); n != 2 {
		t.Fatalf("snap sources left: %d, want 2 (ids %d, %d)", n, a, b)
	}
}
