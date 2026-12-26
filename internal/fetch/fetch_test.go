package fetch

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func testFetcher(strict bool) *Fetcher {
	f := New(strict)
	f.Timeout = 5 * time.Second
	return f
}

// serve starts a server answering every request with status, content type and body.
func serve(t *testing.T, status int, ct, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func mustFetch(t *testing.T, f *Fetcher, u string) Result {
	t.Helper()
	res, err := f.Fetch(context.Background(), u)
	if err != nil {
		t.Fatalf("Fetch(%s): %v", u, err)
	}
	return res
}

func wantErr(t *testing.T, f *Fetcher, u, want string) {
	t.Helper()
	_, err := f.Fetch(context.Background(), u)
	if err == nil || err.Error() != want {
		t.Fatalf("Fetch(%s) error = %v, want %q", u, err, want)
	}
}

func TestFetchHTML(t *testing.T) {
	res := mustFetch(t, testFetcher(false), serve(t, 200, "text/html; charset=utf-8", testPage))
	if res.Kind != KindHTML {
		t.Fatalf("kind = %s", res.Kind)
	}
	if !strings.Contains(res.Body, "| Name | Value |\n|---|---|\n| alpha | 1 |") {
		t.Errorf("no GFM table in:\n%s", res.Body)
	}
	for _, gone := range []string{"SCRIPTBODY", "NAVLINK"} {
		if strings.Contains(res.Body, gone) {
			t.Errorf("%q not removed:\n%s", gone, res.Body)
		}
	}
	res = mustFetch(t, testFetcher(false), serve(t, 200, "application/xhtml+xml", "<p>x<b>y</b></p>"))
	if res.Kind != KindHTML || res.Body != "x**y**" {
		t.Errorf("xhtml: %+v", res)
	}
}

func TestFetchJSONPrettyPrintsKeepingKeyOrder(t *testing.T) {
	res := mustFetch(t, testFetcher(false), serve(t, 200, "application/json", `{"b":1,"a":[1,"x"]}`))
	want := "{\n  \"b\": 1,\n  \"a\": [\n    1,\n    \"x\"\n  ]\n}"
	if res.Kind != KindJSON || res.Body != want {
		t.Fatalf("got %+v", res)
	}
	res = mustFetch(t, testFetcher(false), serve(t, 200, "application/problem+json", `{"title":"t"}`))
	if res.Kind != KindJSON || res.Body != "{\n  \"title\": \"t\"\n}" {
		t.Fatalf("+json: %+v", res)
	}
}

func TestFetchInvalidJSONIsText(t *testing.T) {
	res := mustFetch(t, testFetcher(false), serve(t, 200, "application/json", "{not json"))
	if res.Kind != KindText || res.Body != "{not json" {
		t.Fatalf("got %+v", res)
	}
}

func TestFetchPlainTextTrimmed(t *testing.T) {
	res := mustFetch(t, testFetcher(false), serve(t, 200, "text/plain", "\uFEFF\n  line one\nline two \n\n"))
	if res.Kind != KindText || res.Body != "line one\nline two" {
		t.Fatalf("got %+v", res)
	}
}

func TestFetchErrors(t *testing.T) {
	f := testFetcher(false)
	wantErr(t, f, serve(t, 404, "text/plain", "nope"), "HTTP 404")
	wantErr(t, f, serve(t, 302, "", ""), "HTTP 302") // 3xx without Location is final
	wantErr(t, f, serve(t, 200, "text/html", "<script>x()</script>  "), "empty content")
	wantErr(t, f, serve(t, 200, "text/plain", " \n "), "empty content")
}

func TestFetchRejectsBadURLs(t *testing.T) {
	f := testFetcher(false)
	wantErr(t, f, "file:///etc/passwd", `URL scheme "file:" not allowed (only http: and https:)`)
	wantErr(t, f, "javascript:alert(1)", `URL scheme "javascript:" not allowed (only http: and https:)`)
	wantErr(t, f, "not a url", "invalid URL")
	wantErr(t, f, "http://", "invalid URL")
	wantErr(t, f, "http://169.254.169.254/latest/meta-data/",
		`URL "169.254.169.254" resolves to 169.254.169.254 — blocked (link-local / IMDS / multicast / reserved)`)
}

func TestFetchStrictBlocksLoopback(t *testing.T) {
	u := serve(t, 200, "text/plain", "ok")
	if res := mustFetch(t, testFetcher(false), u); res.Body != "ok" {
		t.Fatalf("non-strict: %+v", res)
	}
	wantErr(t, testFetcher(true), u, `URL "127.0.0.1" resolves to private IP 127.0.0.1 — blocked under CMGO_FETCH_STRICT=1`)
}

// redirector serves /r/N -> /r/N-1 ... /r/0 = "done".
func redirector(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/r/"))
		if n == 0 {
			fmt.Fprint(w, "done")
			return
		}
		http.Redirect(w, r, "/r/"+strconv.Itoa(n-1), http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestFetchRedirectLimit(t *testing.T) {
	base := redirector(t)
	f := testFetcher(false)
	if res := mustFetch(t, f, base+"/r/5"); res.Body != "done" {
		t.Fatalf("5 hops: %+v", res)
	}
	wantErr(t, f, base+"/r/6", "SSRF blocked: redirect chain exceeded 5 hops")
}

func TestFetchRedirectTargetsRevalidated(t *testing.T) {
	to := func(loc string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", loc)
			w.WriteHeader(http.StatusMovedPermanently)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	f := testFetcher(false)
	wantErr(t, f, to("file:///etc/passwd"), "SSRF blocked: redirect to non-http(s) scheme file:")
	wantErr(t, f, to("http://169.254.169.254/latest/meta-data/"), "SSRF blocked: redirect to 169.254.169.254 (block)")
	wantErr(t, f, to("http://[fe80::1]/"), "SSRF blocked: redirect to fe80::1 (block)")
	wantErr(t, f, to("http://%zz/"), "SSRF blocked: invalid redirect Location: http://%zz/")
}

func TestFetchBodyCap(t *testing.T) {
	f := testFetcher(false)
	f.MaxBody = 10
	chunked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.(http.Flusher).Flush() // no Content-Length: forces the LimitReader path
		fmt.Fprint(w, strings.Repeat("x", 100))
	}))
	defer chunked.Close()
	wantErr(t, f, chunked.URL, "Response too large: 11 bytes exceeds 10")

	withCL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "20")
		fmt.Fprint(w, strings.Repeat("y", 20))
	}))
	defer withCL.Close()
	wantErr(t, f, withCL.URL, "Response too large: Content-Length 20 exceeds 10")

	if res := mustFetch(t, f, serve(t, 200, "text/plain", "0123456789")); res.Body != "0123456789" {
		t.Fatalf("exactly at cap: %+v", res)
	}
}

// The name answers 127.0.0.1 on the first lookup and 169.254.169.254 after
// (DNS rebinding). The redirect back to the same name is dialed again
// (Connection: close) and the dialed IP, not the name, is rejected.
func TestFetchDNSRebindingCheckedAtDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		fmt.Fprint(w, "reached the rebound address")
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	var lookups atomic.Int32
	f := testFetcher(false)
	f.resolver = fakeResolver(func(name string, ty dnsmessage.Type) []net.IP {
		if name != "rebind.test." || ty != dnsmessage.TypeA {
			return nil
		}
		if lookups.Add(1) == 1 {
			return []net.IP{net.ParseIP("127.0.0.1")}
		}
		return []net.IP{net.ParseIP("169.254.169.254")}
	})
	wantErr(t, f, fmt.Sprintf("http://rebind.test:%d/", port),
		"SSRF blocked: redirect target rebind.test resolves to 169.254.169.254 (block)")
	if n := lookups.Load(); n != 2 {
		t.Fatalf("A lookups = %d, want 2 (one per dial)", n)
	}
}

func TestFetchDNSErrors(t *testing.T) {
	f := testFetcher(false)
	f.resolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "udp", Err: errors.New("network is down")}
	}}
	_, err := f.Fetch(context.Background(), "http://down.test/")
	if err == nil || !strings.HasPrefix(err.Error(), `DNS lookup failed for "down.test": `) || !strings.HasSuffix(err.Error(), dnsRetryHint) {
		t.Fatalf("transient DNS: %v", err)
	}

	f.resolver = fakeResolver(func(string, dnsmessage.Type) []net.IP { return nil })
	_, err = f.Fetch(context.Background(), "http://nxdomain.test/")
	if err == nil || !strings.HasPrefix(err.Error(), `DNS lookup failed for "nxdomain.test": `) || strings.Contains(err.Error(), "retry once") {
		t.Fatalf("not-found DNS: %v", err)
	}
}

func TestFetchTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	f := testFetcher(false)
	f.Timeout = 100 * time.Millisecond
	_, err := f.Fetch(context.Background(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("error should not repeat the URL: %v", err)
	}
}

// In strict mode a 198.18/15 answer passes only for a host name, and only when
// the resolver is a Fake-IP proxy (upstream security spec §4, Q31).
func TestFakeIPExemption(t *testing.T) {
	r := fakeResolver(func(name string, ty dnsmessage.Type) []net.IP {
		if name == "example.test." && ty == dnsmessage.TypeA {
			return []net.IP{net.ParseIP("198.18.0.5")}
		}
		return nil
	})
	var calls atomic.Int32
	probe := func(answer bool) func(context.Context) bool {
		return func(context.Context) bool { calls.Add(1); return answer }
	}
	dial := func(strict bool, fakeIP func(context.Context) bool, addr string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		c, err := dialContext(strict, r, fakeIP)(ctx, "tcp", addr)
		if c != nil {
			c.Close()
		}
		return err
	}
	var se *ssrfError

	if err := dial(true, probe(true), "example.test:80"); errors.As(err, &se) {
		t.Errorf("(a) strict, Fake-IP resolver: want no SSRF error, got %v", err)
	}
	if err := dial(true, probe(false), "example.test:80"); err == nil || !strings.Contains(err.Error(), "(private)") {
		t.Errorf("(b) strict, real resolver: want (private), got %v", err)
	}
	if err := dial(true, probe(true), "198.18.0.5:80"); err == nil || !strings.Contains(err.Error(), "(private)") {
		t.Errorf("(c) strict, IP literal: want (private), got %v", err)
	}
	calls.Store(0)
	if err := dial(false, probe(true), "example.test:80"); errors.As(err, &se) {
		t.Errorf("(d) non-strict: want no SSRF error, got %v", err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("(d) non-strict: probe called %d times, want 0", n)
	}
}

// The probe resolves a random .invalid name once and caches the verdict.
func TestFakeIPProbe(t *testing.T) {
	var lookups atomic.Int32
	resolver := func(ips ...string) func() *net.Resolver {
		return func() *net.Resolver {
			return fakeResolver(func(name string, ty dnsmessage.Type) []net.IP {
				if !strings.HasSuffix(name, ".invalid.") || ty != dnsmessage.TypeA {
					return nil
				}
				lookups.Add(1)
				var out []net.IP
				for _, s := range ips {
					out = append(out, net.ParseIP(s))
				}
				return out
			})
		}
	}
	p := fakeIPProbe(resolver("198.18.3.4"))
	if !p(context.Background()) || !p(context.Background()) {
		t.Error("Fake-IP answer: want true")
	}
	if n := lookups.Load(); n != 1 {
		t.Errorf("lookups = %d, want 1 (cached)", n)
	}
	if fakeIPProbe(resolver())(context.Background()) {
		t.Error("NXDOMAIN: want false")
	}
	if fakeIPProbe(resolver("198.18.3.4", "8.8.8.8"))(context.Background()) {
		t.Error("mixed answer: want false")
	}
}

// Every hop carries a cmgo User-Agent with no URL in it, and Accept: */*.
func TestFetchHeaders(t *testing.T) {
	var mu sync.Mutex
	var seen []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	mustFetch(t, testFetcher(false), srv.URL+"/")
	if len(seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(seen))
	}
	for i, h := range seen {
		ua := h.Get("User-Agent")
		if !strings.HasPrefix(ua, "cmgo/") || strings.Contains(ua, "http") || h.Get("Accept") != "*/*" {
			t.Errorf("hop %d: User-Agent %q, Accept %q", i, ua, h.Get("Accept"))
		}
	}
}

// redirectRT answers a 302 to loc for start and a 200 "page" for any other
// URL, and records every URL asked.
type redirectRT struct {
	start, loc string
	seen       []string
}

func (r *redirectRT) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	r.seen = append(r.seen, u)
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("page")), Request: req}
	if u == r.start {
		resp.StatusCode = 302
		resp.Header.Set("Location", r.loc)
		resp.Body = io.NopCloser(strings.NewReader(""))
	}
	return resp, nil
}

// An https hop never redirects to http (U:src/core/sandbox/fetch.ts:318-319,
// spec 7a §3); the scheme check still runs first.
func TestFollowRedirectDowngrade(t *testing.T) {
	for _, c := range []struct{ name, start, loc, err string }{
		{"https to http", "https://a.test/x", "http://a.test/y", "redirect from https to http refused (downgrade)"},
		{"https to https", "https://a.test/x", "https://a.test/y", ""},
		{"http to https", "http://a.test/x", "https://a.test/y", ""},
		{"relative on https", "https://a.test/x", "/y", ""},
		{"https to file", "https://a.test/x", "file:///etc/passwd", "SSRF blocked: redirect to non-http(s) scheme file:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rt := &redirectRT{start: c.start, loc: c.loc}
			u, _ := url.Parse(c.start)
			resp, _, err := New(false).follow(context.Background(), rt, u)
			if c.err != "" {
				if err == nil || err.Error() != c.err || len(rt.seen) != 1 {
					t.Fatalf("err %v, seen %q", err, rt.seen)
				}
				return
			}
			if err != nil || resp.StatusCode != 200 || len(rt.seen) != 2 {
				t.Fatalf("resp %v, err %v, seen %q", resp, err, rt.seen)
			}
			resp.Body.Close()
		})
	}
}

func TestFetchDeclaredCharset(t *testing.T) {
	for _, c := range []struct{ name, ct, body, want string }{
		{"header", "text/plain; charset=iso-8859-1", "caf\xe9 d\xe9ploiement", "café déploiement"},
		{"shift_jis", "text/plain; charset=Shift_JIS", "\x93\x8c\x8b\x9e", "東京"},
		{"meta", "text/html", `<html><head><meta charset="windows-1252"></head><body><p>caf` + "\xe9</p></body></html>", "café"},
		{"meta http-equiv", "text/html", `<meta http-equiv="Content-Type" content="text/html; charset=windows-1258"><p>n` + "\xf4i</p>", "nôi"},
		{"header beats meta", "text/html; charset=utf-8", `<meta charset="windows-1252"><p>café</p>`, "café"},
		{"utf-16le", "text/plain; charset=utf-16le", "h\x00i\x00 \x00w\x00", "hi w"},
		{"utf-16 big endian BOM", "text/plain; charset=utf-16", "\xfe\xff\x00h\x00i", "hi"},
		{"utf-16 BOM, no charset", "text/plain", "\xff\xfeh\x00i\x00", "hi"},
		{"meta utf-16 means utf-8", "text/html", `<meta charset="utf-16"><p>café</p>`, "café"},
		{"unknown label", "text/plain; charset=x-nope", "café", "café"},
		{"junk after charset", "text/plain; charset=iso-8859-1; foo", "caf\xe9", "café"},
		{"comma for semicolon", "text/plain, charset=iso-8859-1", "caf\xe9", "café"},
		{"single quotes", "text/plain; charset='iso-8859-1'", "caf\xe9", "café"},
		{"meta content, comma", "text/html", `<meta http-equiv="content-type" content="text/html, charset=iso-8859-1"><p>caf` + "\xe9</p>", "café"},
		{"meta content, bare", "text/html", `<meta http-equiv="content-type" content="charset=iso-8859-1"><p>caf` + "\xe9</p>", "café"},
		{"replacement: hz-gb-2312", "text/plain; charset=hz-gb-2312", "café", "café"},
		{"replacement: iso-2022-kr", "text/plain; charset=iso-2022-kr", "café", "café"},
		{"replacement label", "text/html", `<meta charset="replacement"><p>café</p>`, "café"},
		{"none declared", "text/plain", "caf\xe9", "caf\uFFFD"},
	} {
		if got := mustFetch(t, testFetcher(false), serve(t, 200, c.ct, c.body)).Body; got != c.want {
			t.Errorf("%s: body = %q, want %q", c.name, got, c.want)
		}
	}
}

// Go decodes only the gzip it asked for; any other coding left on the body
// must not be indexed as text.
func TestFetchRejectsUndecodedContentEncoding(t *testing.T) {
	enc := func(ce, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Encoding", ce)
			fmt.Fprint(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for _, ce := range []string{"br", "deflate", "x-gzip", "zstd"} {
		wantErr(t, testFetcher(false), enc(ce, "\x8b\x02\x80"), "Unsupported Content-Encoding: "+ce)
	}
	for _, ce := range []string{"identity", "identity, Identity", " , identity"} {
		if got := mustFetch(t, testFetcher(false), enc(ce, "plain")).Body; got != "plain" {
			t.Errorf("%q: body = %q", ce, got)
		}
	}
	wantErr(t, testFetcher(false), enc("identity, br", "x"), "Unsupported Content-Encoding: br")
	// two header lines: Go then leaves gzip for the caller
	two := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Content-Encoding", "identity")
		w.Header().Add("Content-Encoding", "gzip")
		fmt.Fprint(w, "\x1f\x8b")
	}))
	t.Cleanup(two.Close)
	wantErr(t, testFetcher(false), two.URL, "Unsupported Content-Encoding: gzip")
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write([]byte("unzipped"))
	z.Close()
	if got := mustFetch(t, testFetcher(false), enc("gzip", b.String())).Body; got != "unzipped" {
		t.Errorf("gzip: body = %q", got)
	}
}
