package routing

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
)

// testDeps returns Deps over temp dirs with the MCP server ready. The project
// settings hold the rules tools/golden-gen/gen-hooks.mjs writes.
func testDeps(t *testing.T) Deps {
	t.Helper()
	proj := t.TempDir()
	settings := `{"permissions":{"deny":["Bash(sudo *)","Read(**/.env)"],"ask":["Bash(git push:*)"],"allow":["Bash(curl:*)"]}}`
	if err := os.MkdirAll(filepath.Join(proj, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	return Deps{
		ProjectDir: proj,
		SessionID:  "s1",
		RunDir:     filepath.Join(t.TempDir(), "run"),
		Policy:     security.NewPolicy(proj, t.TempDir()),
		Getenv:     func(string) string { return "" },
		MCPReady:   func() bool { return true },
	}
}

func input(t *testing.T, js string) *hookio.Object {
	t.Helper()
	o, err := hookio.ParseObject([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func bash(cmd string) *hookio.Object {
	o := &hookio.Object{}
	o.SetString("command", cmd)
	return o
}

// echo is the updatedInput JSON of a Bash redirect carrying msg.
func echo(msg string) string {
	return `{"command":` + string(hookio.QuoteString(`echo "`+msg+`"`)) + `}`
}

// check compares dec with the wanted action and payload. payload is the
// reason (deny), the updatedInput JSON (modify) or the context (context).
func check(t *testing.T, name string, dec Decision, action, payload string) {
	t.Helper()
	if dec.Action != action {
		t.Errorf("%s: action %q, want %q", name, dec.Action, action)
		return
	}
	var got string
	switch action {
	case "deny", "ask":
		got = dec.Reason
	case "modify":
		b, err := dec.UpdatedInput.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		got = string(b)
	case "context":
		got = dec.AdditionalContext
	}
	if got != payload {
		t.Errorf("%s: payload\n got %s\nwant %s", name, got, payload)
	}
}

func TestRouteBashRedirects(t *testing.T) {
	d := testDeps(t)
	dec := Route("Bash", bash("curl https://x.com"), false, d)
	check(t, "curl", dec, "modify", echo(curlMessage))
	if r := dec.Redirect; r == nil || *r != (Redirect{Tool: "Bash", Type: "bash-redirected", BytesAvoided: 8192, Summary: "curl https://x.com"}) {
		t.Errorf("curl redirect = %+v", r)
	}
	check(t, "inline", Route("Bash", bash(`node -e "fetch('https://a.b')"`), false, d), "modify", echo(inlineMessage))
	check(t, "build", Route("Bash", bash("./gradlew build"), false, d), "modify", echo(buildMessage("./gradlew build")))
	if r := Route("Bash", bash("./gradlew build"), false, d).Redirect; r != nil {
		t.Errorf("build redirect = %+v, want none", r)
	}
	// R1 P6: all curl segments safe ends routing, the build tool included.
	check(t, "safe curl", Route("Bash", bash("curl -s -o f u && mvn test"), false, d), "", "")
	// An allow rule does not stop the redirect (golden #16).
	check(t, "allowed curl", Route("Bash", bash("curl https://allowed.example"), false, d), "modify", echo(curlMessage))
}

func TestRouteBashSummary(t *testing.T) {
	cmd := "curl " + strings.Repeat("\U0001F600", 120) // 245 UTF-16 units
	dec := Route("Bash", bash(cmd), false, testDeps(t))
	if dec.Redirect == nil || hookio.JSLen(dec.Redirect.Summary) != 199 || !strings.HasPrefix(cmd, dec.Redirect.Summary) {
		t.Errorf("summary = %+v; want the first 199 units (no split pair)", dec.Redirect)
	}
}

func TestRouteGating(t *testing.T) {
	d := testDeps(t)
	notReady := d
	notReady.MCPReady = func() bool { return false }
	for _, c := range []struct{ tool, in string }{
		{"Bash", `{"command":"curl https://x.com"}`},
		{"Bash", `{"command":"node -e \"fetch('https://a.b')\""}`},
		{"Bash", `{"command":"./gradlew build"}`},
		{"WebFetch", `{"url":"https://e.com"}`},
	} {
		check(t, c.in+" subagent", Route(c.tool, input(t, c.in), true, d), "", "")
		check(t, c.in+" not ready", Route(c.tool, input(t, c.in), false, notReady), "", "")
	}
	// Security and the Agent rewrite still apply in a subagent.
	check(t, "subagent deny", Route("Bash", bash("sudo ls"), true, d), "deny", "Blocked by security policy: matches deny pattern Bash(sudo *)")
	if dec := Route("Agent", input(t, `{"prompt":"x","subagent_type":"Bash"}`), true, notReady); dec.Action != "modify" {
		t.Errorf("subagent Agent action %q", dec.Action)
	}
}

func TestRouteBashSecurity(t *testing.T) {
	d := testDeps(t)
	check(t, "deny", Route("Bash", bash("sudo rm -rf /"), false, d), "deny", "Blocked by security policy: matches deny pattern Bash(sudo *)")
	check(t, "chained deny", Route("Bash", bash("echo ok && sudo ls"), false, d), "deny", "Blocked by security policy: matches deny pattern Bash(sudo *)")
	check(t, "ask", Route("Bash", bash("git push origin main"), false, d), "ask", "")
	d.Policy = nil
	check(t, "no policy", Route("Bash", bash("sudo ls"), false, d), "", "")
}

// nudgeEnv sets CMGO_BASH_NUDGE_MIN_COMMAND_BYTES to v.
func nudgeEnv(v string) func(string) string {
	return func(k string) string {
		if k == "CMGO_BASH_NUDGE_MIN_COMMAND_BYTES" {
			return v
		}
		return ""
	}
}

// The Bash tip is off by default; the nudge env var turns it on, once per session.
func TestRouteBashGuidance(t *testing.T) {
	check(t, "off by default", Route("Bash", bash("npm install"), false, testDeps(t)), "", "")
	d := testDeps(t)
	d.Getenv = nudgeEnv("1")
	check(t, "bounded", Route("Bash", bash("git status"), false, d), "", "")
	check(t, "first", Route("Bash", bash("npm install"), false, d), "context", bashGuidance)
	check(t, "second", Route("Bash", bash("find /"), false, d), "", "")
	check(t, "subagent", Route("Bash", bash("find ."), true, func() Deps { d := testDeps(t); d.Getenv = nudgeEnv("1"); return d }()), "context", bashGuidance)
	if strings.Contains(bashGuidance, "ctx_batch_execute") || !strings.Contains(bashGuidance, "mcp__cmgo__ctx_batch(commands, queries)") {
		t.Errorf("bash tip names: %s", bashGuidance)
	}
}

func TestRouteBashNudgeThreshold(t *testing.T) {
	for _, c := range []struct{ env, cmd, want string }{
		{"", "find / -type f", ""}, // unset: off
		{"64", "ps aux", ""},
		{"16", "find / -type f -name '*.log' -exec cat {} +", "context"},
		{"7", "ps aux", ""},           // 6 bytes, below the threshold
		{"6", "ps aux", "context"},    // at the threshold
		{"5abc", "ps aux", "context"}, // parseInt
		{"0", "ps", ""},
		{"-5", "ps", ""},
		{"abc", "ps", ""},
		{"100001", "ps", ""},
		{"4096", "curl https://x.io", "modify"}, // redirects are never relaxed
	} {
		d := testDeps(t)
		d.Getenv = nudgeEnv(c.env)
		if got := Route("Bash", bash(c.cmd), false, d).Action; got != c.want {
			t.Errorf("env %q cmd %q: action %q, want %q", c.env, c.cmd, got, c.want)
		}
	}
}

func TestRouteWebFetch(t *testing.T) {
	d := testDeps(t)
	for i := 0; i < 2; i++ { // never throttled
		dec := Route("WebFetch", input(t, `{"url":"https://example.com/a","prompt":"p"}`), false, d)
		check(t, "webfetch", dec, "deny", webFetchMessage("https://example.com/a"))
		if r := dec.Redirect; r == nil || *r != (Redirect{Tool: "WebFetch", Type: "webfetch-redirected", BytesAvoided: 16384, Summary: "https://example.com/a"}) {
			t.Errorf("webfetch redirect = %+v", r)
		}
	}
	check(t, "webfetch no url", Route("WebFetch", input(t, `{}`), false, d), "deny", webFetchMessage(""))
}

// Tips are dropped (upstream surface spec §2.6, D2): Read, Grep and plain Bash
// route nothing and leave no guidance marker.
func TestRouteNoTips(t *testing.T) {
	d := testDeps(t)
	dir := t.TempDir()
	big, small := filepath.Join(dir, "big.txt"), filepath.Join(dir, "small.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 60000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(small, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rd := func(p string) *hookio.Object { o := &hookio.Object{}; o.SetString("file_path", p); return o }
	for name, dec := range map[string]Decision{
		"read big":   Route("Read", rd(big), false, d),
		"read small": Route("Read", rd(small), false, d),
		"grep":       Route("Grep", input(t, `{"pattern":"x"}`), false, d),
		"bash ls":    Route("Bash", bash("ls -la"), false, d),
		"bash find":  Route("Bash", bash("find /"), false, d),
	} {
		if dec.Action != "" || dec.AdditionalContext != "" || dec.Redirect != nil {
			t.Errorf("%s: %+v, want Decision{}", name, dec)
		}
	}
	if ents, _ := os.ReadDir(d.RunDir); slices.ContainsFunc(ents, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), "guidance-") }) {
		t.Errorf("guidance marker dir created: %v", ents)
	}
}

// The Agent prompt block is dropped (D3); only subagent_type Bash is rewritten.
func TestRouteAgent(t *testing.T) {
	d := testDeps(t)
	check(t, "explore", Route("Agent", input(t, `{"prompt":"p","subagent_type":"Explore"}`), false, d), "", "")
	check(t, "no type", Route("Agent", input(t, `{"prompt":"p"}`), false, d), "", "")
	in := input(t, `{"prompt":"p","subagent_type":"Bash"}`)
	check(t, "bash", Route("Agent", in, false, d), "modify", `{"prompt":"p","subagent_type":"general-purpose"}`)
	if b, _ := in.MarshalJSON(); string(b) != `{"prompt":"p","subagent_type":"Bash"}` {
		t.Errorf("input changed to %s", b)
	}
}

func TestWebFetchMessageNames(t *testing.T) {
	dec := Route("WebFetch", input(t, `{"url":"https://example.com/a"}`), false, testDeps(t))
	if !strings.Contains(dec.Reason, "mcp__cmgo__ctx_index(url: \"") || strings.Contains(dec.Reason, "fetch_and_index") {
		t.Errorf("webfetch reason: %s", dec.Reason)
	}
	if !strings.Contains(curlMessage, "mcp__cmgo__ctx_index(url, source)") || strings.Contains(curlMessage, "fetch_and_index") {
		t.Errorf("curl message: %s", curlMessage)
	}
	for _, s := range []string{bashReadLong, bashReadShort} {
		if strings.Contains(s, "ctx_execute_file") || strings.Contains(s, "ctx_batch_execute") {
			t.Errorf("old tool name in %q", s)
		}
	}
}

func TestRouteCtxAsk(t *testing.T) {
	const askReason = "cmgo: this call matches your ask rule Bash(git push:*)"
	const ex, ba = "mcp__cmgo__ctx_execute", "mcp__cmgo__ctx_batch"
	d := testDeps(t)
	cases := []struct {
		name, tool, in, action, reason string
	}{
		{"shell ask", ex, `{"language":"shell","code":"git push origin"}`, "ask", askReason},
		{"python ask", ex, `{"language":"python","code":"import os\nos.system('git push')"}`, "ask", askReason},
		{"no hit", ex, `{"language":"shell","code":"ls"}`, "", ""},
		{"deny and ask", ex, `{"language":"shell","code":"sudo ls && git push"}`, "", ""},
		{"batch ask", ba, `{"commands":["ls","git push x"],"queries":["a"]}`, "ask", askReason},
		{"batch deny later", ba, `{"commands":["git push","sudo ls"]}`, "", ""},
		{"bad input code number", ex, `{"language":"shell","code":5}`, "", ""},
		{"bad input commands string", ba, `{"commands":"git push"}`, "", ""},
		{"bad input commands number", ba, `{"commands":["git push",5]}`, "", ""},
		{"bad input commands empty", ba, `{"commands":[]}`, "", ""},
		{"bad input empty", ex, `{}`, "", ""},
		{"bad input batch empty", ba, `{}`, "", ""},
	}
	for _, c := range cases {
		check(t, c.name, Route(c.tool, input(t, c.in), false, d), c.action, c.reason)
	}
	check(t, "subagent", Route(ex, input(t, cases[0].in), true, d), "ask", askReason)
	d.Policy = nil
	check(t, "no policy", Route(ex, input(t, cases[0].in), false, d), "", "")
}

// Both rows match a rule only through unwrap: testDeps holds no rule for
// `timeout` or an assignment.
func TestRouteUnwrap(t *testing.T) {
	d := testDeps(t)
	check(t, "ctx_execute", Route("mcp__cmgo__ctx_execute", input(t, `{"language":"shell","code":"timeout 5 git push x"}`), false, d),
		"ask", "cmgo: this call matches your ask rule Bash(git push:*)")
	check(t, "bash deny", Route("Bash", bash("FOO=1 sudo ls"), false, d), "deny", "Blocked by security policy: matches deny pattern Bash(sudo *)")
}
