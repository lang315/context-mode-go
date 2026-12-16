package hookcmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/compact"
	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/store"
)

const (
	persistedIntent = "Run the store tests"
	persistedLabel  = "bash:" + persistedIntent + "#tu1"
	persistedCap    = 1 << 20
)

// persistedEnv is compactEnv with a scratch CLAUDE_CONFIG_DIR.
func persistedEnv(t testing.TB) map[string]string {
	t.Helper()
	env := compactEnv(t)
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(filepath.Dir(env["HOME"]), "claude")
	return env
}

// writePersisted writes content at <CLAUDE_CONFIG_DIR>/projects/-p/<sid>/tool-results/<name>.
func writePersisted(t testing.TB, env map[string]string, sid, name string, content []byte) string {
	t.Helper()
	dir := filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p", sid, "tool-results")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// persistedInput is a Bash posttooluse payload as Claude Code sends it for a
// persisted output: stdout holds the file's first 30,000 bytes.
func persistedInput(sid, cmd, path, head, stderr string, size int, extra string) string {
	return `{"session_id":` + string(hookio.QuoteString(sid)) + `,"tool_use_id":"tu1","tool_name":"Bash","tool_input":{"command":` +
		string(hookio.QuoteString(cmd)) + `,"description":"` + persistedIntent + `"},"tool_response":{"stdout":` +
		string(hookio.QuoteString(head)) + `,"stderr":` + string(hookio.QuoteString(stderr)) +
		`,"interrupted":false,"isImage":false,"noOutputExpected":false,"persistedOutputPath":` + string(hookio.QuoteString(path)) +
		`,"persistedOutputSize":` + fmt.Sprint(size) + `}` + extra + `}`
}

func head30k(b []byte) string { return string(b[:min(len(b), 30000)]) }

// seqOutput is `seq 1 n` output cut to size bytes.
func seqOutput(size int) []byte {
	var b bytes.Buffer
	for i := 1; b.Len() < size; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	return b.Bytes()[:size]
}

func persistedSource(t *testing.T, env map[string]string) int64 {
	t.Helper()
	var id int64
	if err := metaDB(t, env).QueryRow("SELECT id FROM sources WHERE label = ?", persistedLabel).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPersistedReplaced(t *testing.T) {
	env := persistedEnv(t)
	content := append(seqOutput(200<<10), []byte("tail-marker-4242 at the end\n")...)
	const stderr = "warn: slow"
	path := writePersisted(t, env, "s1", "f.txt", content)
	out := callHook(t, env, "posttooluse", persistedInput("s1", "go test ./internal/store", path, head30k(content), stderr, len(content), ""))
	o, err := hookio.ParseObject([]byte(out))
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	hso, _ := o.Object("hookSpecificOutput")
	u, ok := hso.Object("updatedToolOutput")
	if !ok || strings.Join(u.Keys(), ",") != "stdout,stderr,interrupted,isImage" {
		t.Fatalf("updatedToolOutput: %q", out)
	}
	stdout, _ := u.String("stdout")
	stderrOut, _ := u.String("stderr")
	if img, _ := u.Bool("isImage"); img || stderrOut != "" {
		t.Fatalf("shape: %q", out)
	}
	output := compact.Output(string(content), stderr)
	id := persistedSource(t, env)
	// stderr is not in Claude Code's file, so the line names stdout.
	want := compact.FileLine(path, true, string(content)) + "\n" + compact.HandleLine(persistedIntent, store.SourceHandle(id), len(output))
	if !strings.HasPrefix(want, `Full stdout: `) || !strings.HasSuffix(stdout, "\n\n"+want) || strings.Contains(stdout, " Verbatim:") {
		t.Fatalf("stdout ends %q", stdout[max(0, len(stdout)-400):])
	}
	var body string
	if err := metaDB(t, env).QueryRow("SELECT body FROM source_text WHERE source_id = ?", id).Scan(&body); err != nil || body != output {
		t.Fatalf("source_text: %d B, want %d, %v", len(body), len(output), err)
	}
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hits, err := st.SearchWithFallback("tail-marker-4242", store.SearchOpts{Project: config.Resolve(env["CLAUDE_PROJECT_DIR"]).Key, Source: persistedLabel, SourceExact: true})
	if err != nil || len(hits) == 0 || !strings.Contains(hits[0].Content, "tail-marker-4242") {
		t.Fatalf("search = %+v, %v", hits, err)
	}
	var kept, ret int64
	if err := metaDB(t, env).QueryRow("SELECT bytes_kept, bytes_returned FROM tool_stats WHERE server_id = 'hook' AND tool = 'bash-compact' AND window = 's1'").Scan(&kept, &ret); err != nil || kept != 0 || ret == 0 {
		t.Fatalf("tool_stats kept %d returned %d, %v", kept, ret, err)
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

// A subagent's persisted output points to Claude Code's file and writes no
// cmgo-*.txt (subagent-compact spec §2.2).
func TestPersistedSubagent(t *testing.T) {
	env := persistedEnv(t)
	content := seqOutput(200 << 10)
	path := writePersisted(t, env, "s1", "f.txt", content)
	tp := filepath.Join(env["CLAUDE_CONFIG_DIR"], "projects", "-p", "s1.jsonl")
	extra := `,"agent_id":"a1","agent_type":"general-purpose","transcript_path":` + string(hookio.QuoteString(tp))
	out := callHook(t, env, "posttooluse", persistedInput("s1", "go test ./internal/store", path, head30k(content), "", len(content), extra))
	o, err := hookio.ParseObject([]byte(out))
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	hso, _ := o.Object("hookSpecificOutput")
	u, _ := hso.Object("updatedToolOutput")
	stdout, _ := u.String("stdout")
	want := compact.FileLine(path, false, string(content)) + "\n" + compact.HandleLine(persistedIntent, store.SourceHandle(persistedSource(t, env)), len(content))
	if !strings.HasSuffix(stdout, "\n\n"+want) {
		t.Fatalf("stdout ends %q", stdout[max(0, len(stdout)-400):])
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "cmgo-*")); len(m) != 0 {
		t.Fatalf("wrote %q", m)
	}
	var at string
	if err := metaDB(t, env).QueryRow("SELECT agent_type FROM sources WHERE label = ?", persistedLabel).Scan(&at); err != nil || at != "general-purpose" {
		t.Fatalf("agent_type %q, %v", at, err)
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

func TestPersistedRefused(t *testing.T) {
	content := seqOutput(100 << 10)
	const logLine = "persisted output path is outside this session's tool-results dir"
	cases := []struct {
		name string
		sid  string
		path func(t *testing.T, env map[string]string) string
		log  bool
	}{
		{"other session", "s1", func(t *testing.T, env map[string]string) string {
			return writePersisted(t, env, "s2", "f.txt", content)
		}, true},
		{"outside projects", "s1", func(t *testing.T, env map[string]string) string {
			p := filepath.Join(env["CLAUDE_CONFIG_DIR"], "elsewhere", "f.txt")
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, content, 0o644)
			return p
		}, true},
		{"symlink", "s1", func(t *testing.T, env map[string]string) string {
			real := writePersisted(t, env, "s1", "real.txt", content)
			link := filepath.Join(filepath.Dir(real), "link.txt")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			return link
		}, true},
		{"dot-dot", "s1", func(t *testing.T, env map[string]string) string {
			dir := filepath.Dir(writePersisted(t, env, "s1", "x.txt", content))
			p := filepath.Join(env["CLAUDE_CONFIG_DIR"], "outside.txt")
			os.WriteFile(p, content, 0o644)
			return dir + "/../../../../outside.txt"
		}, true},
		{"fifo", "s1", func(t *testing.T, env map[string]string) string {
			dir := filepath.Dir(writePersisted(t, env, "s1", "x.txt", content))
			p := filepath.Join(dir, "fifo.txt")
			if err := syscall.Mkfifo(p, 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}, false},
		{"non-UTF-8", "s1", func(t *testing.T, env map[string]string) string {
			return writePersisted(t, env, "s1", "bin.txt", append(bytes.Repeat([]byte("ok line\n"), 5000), 0xff, 0xfe, '\n'))
		}, false},
		{"session dir is a link", "s1", func(t *testing.T, env map[string]string) string {
			other := writePersisted(t, env, "s2", "f.txt", content)
			s2 := filepath.Dir(filepath.Dir(other))
			if err := os.Symlink(s2, filepath.Join(filepath.Dir(s2), "s1")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(filepath.Dir(s2), "s1", "tool-results", "f.txt")
		}, true},
		{"tool-results is a link", "s1", func(t *testing.T, env map[string]string) string {
			other := writePersisted(t, env, "s2", "f.txt", content)
			s1 := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(other))), "s1")
			if err := os.MkdirAll(s1, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Dir(other), filepath.Join(s1, "tool-results")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(s1, "tool-results", "f.txt")
		}, true},
		{"session id with slash", "s1/x", func(t *testing.T, env map[string]string) string {
			return writePersisted(t, env, "s1", "f.txt", content)
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := persistedEnv(t)
			path := c.path(t, env)
			done := make(chan string, 1)
			go func() {
				done <- callHook(t, env, "posttooluse", persistedInput(c.sid, "go test ./...", path, head30k(content), "", len(content), ""))
			}()
			var out string
			select {
			case out = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("hook blocked")
			}
			if out != "" {
				t.Fatalf("printed %q", out[:min(len(out), 300)])
			}
			log := hookErrors(env)
			if c.log != strings.Contains(log, logLine) || strings.Contains(log, env["CLAUDE_CONFIG_DIR"]) || strings.Contains(log, filepath.Base(path)) {
				t.Fatalf("log %q", log)
			}
			if !c.log && log != "" {
				t.Fatalf("log %q", log)
			}
		})
	}
}

// Review Focus 3: exactly 1 MiB is replaced; 1 MiB + 1 B is left alone, unlogged.
func TestPersistedCapEdge(t *testing.T) {
	for _, c := range []struct {
		size     int
		replaced bool
	}{{persistedCap, true}, {persistedCap + 1, false}} {
		env := persistedEnv(t)
		content := seqOutput(c.size)
		path := writePersisted(t, env, "s1", "f.txt", content)
		out := callHook(t, env, "posttooluse", persistedInput("s1", "seq 1 999999", path, head30k(content), "", c.size, ""))
		if got := strings.Contains(out, "updatedToolOutput"); got != c.replaced {
			t.Fatalf("%d B: replaced %v, out %q", c.size, got, out[:min(len(out), 200)])
		}
		if s := hookErrors(env); s != "" {
			t.Fatalf("%d B: errors logged: %s", c.size, s)
		}
	}
}

// Review Focus 2: a file gone before the hook reads it: no output, no log.
func TestPersistedMissing(t *testing.T) {
	env := persistedEnv(t)
	content := seqOutput(100 << 10)
	path := filepath.Join(filepath.Dir(writePersisted(t, env, "s1", "x.txt", content)), "gone.txt")
	if out := callHook(t, env, "posttooluse", persistedInput("s1", "go test ./...", path, head30k(content), "", len(content), "")); out != "" {
		t.Fatalf("printed %q", out[:min(len(out), 300)])
	}
	if s := hookErrors(env); s != "" {
		t.Fatalf("errors logged: %s", s)
	}
}

// Review Focus 1: a 1 MiB output with no newline.
func TestPersistedSingleLine(t *testing.T) {
	env := persistedEnv(t)
	content := bytes.Repeat([]byte("x"), persistedCap)
	path := writePersisted(t, env, "s1", "f.txt", content)
	out := callHook(t, env, "posttooluse", persistedInput("s1", "go test ./...", path, head30k(content), "", len(content), ""))
	o, err := hookio.ParseObject([]byte(out))
	if err != nil {
		t.Fatalf("%v: %q", err, out[:min(len(out), 300)])
	}
	hso, _ := o.Object("hookSpecificOutput")
	u, _ := hso.Object("updatedToolOutput")
	stdout, _ := u.String("stdout")
	if stdout == "" || len(stdout) >= 4096 {
		t.Fatalf("replacement is %d B", len(stdout))
	}
	want := compact.FileLine(path, false, string(content)) + "\n" + compact.HandleLine(persistedIntent, store.SourceHandle(persistedSource(t, env)), len(content))
	if !strings.Contains(want, "(a line is too long for Read; use ctx_search.)") || !strings.HasSuffix(stdout, "\n\n"+want) {
		t.Fatalf("stdout ends %q", stdout[max(0, len(stdout)-400):])
	}
	st, err := store.Open(filepath.Join(env["CMGO_DIR"], "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	chunks, err := st.SourceChunks(persistedSource(t, env))
	if err != nil || len(chunks) == 0 {
		t.Fatalf("%d chunks, %v", len(chunks), err)
	}
	for i, c := range chunks {
		if len(c.Content) > store.ChunkMaxBytes {
			t.Fatalf("chunk %d is %d B", i, len(c.Content))
		}
	}
}

// The persisted path keeps the other skips (spec §7 step 3).
func TestPersistedSkips(t *testing.T) {
	content := seqOutput(100 << 10)
	cases := []struct {
		name, cmd, extra string
		image, mcpDown   bool
	}{
		{name: "image", cmd: "go test ./...", image: true},
		{name: "full marker", cmd: "go test ./... # cmgo:full"},
		{name: "reading command", cmd: "cat big.log"},
		{name: "MCP down", cmd: "go test ./...", mcpDown: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := persistedEnv(t)
			if c.mcpDown {
				os.RemoveAll(filepath.Join(env["CMGO_DIR"], "run"))
			}
			path := writePersisted(t, env, "s1", "f.txt", content)
			in := persistedInput("s1", c.cmd, path, head30k(content), "", len(content), "")
			if c.image {
				in = strings.Replace(in, `"isImage":false`, `"isImage":true`, 1)
			}
			if out := callHook(t, env, "posttooluse", in); out != "" {
				t.Fatalf("printed %q", out[:min(len(out), 300)])
			}
		})
	}
}

// BenchmarkHookPersisted1MiB runs the posttooluse handler in-process on a
// 1 MiB persisted `seq` output (PR 4 plan decision 5), with a fresh
// tool_use_id each iteration, as every real Bash call has.
func BenchmarkHookPersisted1MiB(b *testing.B) {
	env := persistedEnv(b)
	content := seqOutput(persistedCap)
	path := writePersisted(b, env, "s1", "f.txt", content)
	in := persistedInput("s1", "seq 1 999999", path, head30k(content), "", len(content), "")
	getenv := func(k string) string { return env[k] }
	b.ResetTimer()
	for i := range b.N {
		var out bytes.Buffer
		stdin := strings.Replace(in, `"tool_use_id":"tu1"`, `"tool_use_id":`+string(hookio.QuoteString(fmt.Sprintf("tu%d", i))), 1)
		Run("posttooluse", IO{Getenv: getenv, Getwd: os.Getwd, Stdin: strings.NewReader(stdin), Stdout: &out, Now: time.Now})
		if !bytes.Contains(out.Bytes(), []byte("updatedToolOutput")) {
			b.Fatalf("not replaced: %q", out.String())
		}
	}
	b.StopTimer()
	if s := hookErrors(env); s != "" {
		b.Fatalf("errors logged: %s", s)
	}
}
