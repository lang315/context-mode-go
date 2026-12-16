package mcpserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lang315/context-mode-go/internal/fetch"
	"github.com/lang315/context-mode-go/internal/store"
)

// fetchSite serves fixed pages on loopback and counts hits per path.
type fetchSite struct {
	*httptest.Server
	hits map[string]*atomic.Int32
}

func newFetchSite(t *testing.T) *fetchSite {
	t.Helper()
	pages := map[string][2]string{ // path -> {content type, body}
		"/page":      {"text/html; charset=utf-8", "<html><head><title>T</title><script>x()</script></head><body><h1>Alpha Guide</h1><p>The zebrafish protocol.</p></body></html>"},
		"/data.json": {"application/json", `{"alpha":{"beta":"zebrafish"},"gamma":[1,2]}`},
		"/bad.json":  {"application/json", `{not json zebrafish`},
		"/plain":     {"text/plain", "line one zebrafish\nline two"},
		"/empty":     {"text/plain", "  \n "},
	}
	s := &fetchSite{hits: map[string]*atomic.Int32{}}
	for p := range pages {
		s.hits[p] = &atomic.Int32{}
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pg, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.hits[r.URL.Path].Add(1)
		w.Header().Set("Content-Type", pg[0])
		fmt.Fprint(w, pg[1])
	}))
	t.Cleanup(s.Close)
	return s
}

func searchSource(t *testing.T, h *harness, q, label string) []store.SearchResult {
	t.Helper()
	res, err := h.Deps.Store.SearchWithFallback(q, store.SearchOpts{Project: h.Deps.Cfg.ProjectKey, Source: label, SourceExact: true, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func indexCall(u string, extra ...any) string {
	return args(append([]any{"url", u}, extra...)...)
}

func TestIndexURL(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	u := site.URL + "/page"
	text, isErr := h.call("ctx_index", indexCall(u))
	if isErr || text != "Indexed 1 source(s), 1 chunk(s) from s1. Label: "+u {
		t.Fatalf("isError=%v text %q", isErr, text)
	}
	res := searchSource(t, h, "zebrafish", u)
	if len(res) == 0 || res[0].Title != "Alpha Guide" {
		t.Fatalf("not searchable: %+v", res)
	}
	// Every call fetches: no cache any more.
	h.call("ctx_index", indexCall(u))
	if n := site.hits["/page"].Load(); n != 2 {
		t.Fatalf("hits = %d, want 2", n)
	}
}

func TestIndexURLSource(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	u := site.URL + "/page"
	if text, _ := h.call("ctx_index", indexCall(u, "source", "docs")); text != "Indexed 1 source(s), 1 chunk(s) from s1. Label: docs" {
		t.Fatalf("text %q", text)
	}
	if text, _ := h.call("ctx_index", indexCall(u, "source", "")); text != "Indexed 1 source(s), 1 chunk(s) from s2. Label: "+u {
		t.Fatalf("empty source: %q", text)
	}
}

func TestIndexReplyHandle(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	u := site.URL + "/page"
	if text, isErr := h.call("ctx_index", indexCall(u)); isErr || text != "Indexed 1 source(s), 1 chunk(s) from s1. Label: "+u {
		t.Fatalf("isError=%v text %q", isErr, text)
	}
}

func TestIndexReplyLongLabel(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	long := "label-" + strings.Repeat("x", 294)
	want := "Indexed 1 source(s), 1 chunk(s) from s1. Its label (300 B): " + long[:32] + "…; ctx_search({queries:[], source:\"s1\"}) reads it whole."
	if text, isErr := h.call("ctx_index", indexCall(site.URL+"/page", "source", long)); isErr || text != want {
		t.Fatalf("isError=%v text %q", isErr, text)
	}
}

func TestIndexURLContentRouting(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	for path, title := range map[string]string{"/data.json": "alpha", "/bad.json": "", "/plain": ""} {
		u := site.URL + path
		if text, isErr := h.call("ctx_index", indexCall(u)); isErr || !strings.HasPrefix(text, "Indexed 1 source(s), ") {
			t.Fatalf("%s: isError=%v text %q", path, isErr, text)
		}
		if res := searchSource(t, h, "zebrafish", u); len(res) == 0 || res[0].Title != title {
			t.Fatalf("%s: want chunk titled %q, got %+v", path, title, res)
		}
	}
}

func TestIndexURLError(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	for u, want := range map[string]string{
		site.URL + "/missing": "Failed to fetch " + site.URL + "/missing: HTTP 404",
		site.URL + "/empty":   "Fetched " + site.URL + "/empty but got empty content",
		"ftp://x/y":           `Failed to fetch ftp://x/y: URL scheme "ftp:" not allowed (only http: and https:)`,
	} {
		if text, isErr := h.call("ctx_index", indexCall(u)); !isErr || text != want {
			t.Errorf("%s: isError=%v text %q, want %q", u, isErr, text, want)
		}
	}
}

func TestIndexStrictSSRF(t *testing.T) {
	site := newFetchSite(t)
	h := newHarness(t, nil)
	h.Deps.Fetch = fetch.New(true)
	u := site.URL + "/page"
	text, isErr := h.call("ctx_index", indexCall(u))
	if !isErr || text != "Failed to fetch "+u+`: URL "127.0.0.1" resolves to private IP 127.0.0.1 — blocked under CMGO_FETCH_STRICT=1` {
		t.Fatalf("isError=%v text:\n%s", isErr, text)
	}
	if n := site.hits["/page"].Load(); n != 0 {
		t.Fatalf("strict mode must not reach the server; hits=%d", n)
	}
}

func TestIndexStrict(t *testing.T) {
	h := newHarness(t, nil)
	for raw, want := range map[string]string{
		`{"url":"x","ttl":5}`: `ctx_index: Unknown field "ttl". Fix: use "queries". Correct call: ctx_index({path:"docs/api.md"})`,
		`{}`:                  `Pass exactly one of path, content, url. Fix: drop the extra field.`,
	} {
		if got, isErr := h.call("ctx_index", raw); got != want || !isErr {
			t.Errorf("%s: got %q (isError %v)", raw, got, isErr)
		}
	}
}

// The downgrade refusal reaches the ctx_index reply in cmgo's fetch error
// wording (spec 7a §3).
func TestFetchErrorTextDowngrade(t *testing.T) {
	got := fetchErrorText("https://a.test/x", errors.New("redirect from https to http refused (downgrade)"))
	if want := "Failed to fetch https://a.test/x: redirect from https to http refused (downgrade)"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}
