package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONQuoteMatchesJSONStringify(t *testing.T) {
	cases := map[string]string{
		`/a/b.txt`:      `"/a/b.txt"`,
		`/a "q" \ b`:    `"/a \"q\" \\ b"`,
		`/x<y>&z`:       `"/x<y>&z"`,
		"/caf\u00e9/日本": "\"/caf\u00e9/日本\"",
	}
	for in, want := range cases {
		if got := jsonQuote(in); got != want {
			t.Errorf("jsonQuote(%q) = %s; want %s", in, got, want)
		}
	}
}

func TestWrapJS(t *testing.T) {
	main := jsCounters + "await 1\n}\n__cm_main().catch(e=>{console.error(e);process.exitCode=1});"
	end := "\n})(typeof require!=='undefined'?require:null);"
	if got := wrapJS("await 1", false); got != main+end {
		t.Errorf("wrapJS = %q", got)
	}
	if got := wrapJS("await 1", true); got != main+"\nsetInterval(()=>{},2147483647);"+end {
		t.Errorf("wrapJS background = %q", got)
	}
}

func TestPrepareCode(t *testing.T) {
	// JS gets the wrapper.
	if got := prepareCode(JavaScript, "x", "/p", false); !strings.Contains(got, "__cm_main") {
		t.Errorf("js execute not wrapped: %q", got)
	}
	// Go without package is wrapped; with package left alone.
	if got := prepareCode(Go, `fmt.Println("hi")`, "/p", false); got != "package main\n\nimport \"fmt\"\n\nfunc main() {\nfmt.Println(\"hi\")\n}\n" {
		t.Errorf("go wrap = %q", got)
	}
	full := "package main\nfunc main(){}\n"
	if got := prepareCode(Go, full, "/p", false); got != full {
		t.Errorf("go with package changed: %q", got)
	}
	// PHP open tag.
	if got := prepareCode(PHP, "echo 1;", "/p", false); got != "<?php\necho 1;" {
		t.Errorf("php = %q", got)
	}
	if got := prepareCode(PHP, "  <?php echo 1;", "/p", false); got != "  <?php echo 1;" {
		t.Errorf("php with tag = %q", got)
	}
	// Elixir mix project prefix.
	proj := t.TempDir()
	if got := prepareCode(Elixir, "IO.puts 1", proj, false); got != "IO.puts 1" {
		t.Errorf("elixir without mix.exs = %q", got)
	}
	os.WriteFile(filepath.Join(proj, "mix.exs"), nil, 0o644)
	want := "Path.wildcard(Path.join(\"" + proj + "/_build/dev/lib\", \"*/ebin\"))\n|> Enum.each(&Code.prepend_path/1)\n\nIO.puts 1"
	if got := prepareCode(Elixir, "IO.puts 1", proj, false); got != want {
		t.Errorf("elixir mix = %q", got)
	}
}

func TestWriteScript(t *testing.T) {
	dir := t.TempDir()
	fp, err := writeScript(dir, Shell, "echo hi", "/a b/bin:/it's")
	if err != nil {
		t.Fatal(err)
	}
	if fp != filepath.Join(dir, "script.sh") {
		t.Errorf("path = %s", fp)
	}
	b, _ := os.ReadFile(fp)
	if string(b) != "export PATH='/a b/bin:/it'\\''s'\necho hi" {
		t.Errorf("shell content = %q", b)
	}
	if st, _ := os.Stat(fp); st.Mode().Perm() != 0o700 {
		t.Errorf("shell mode = %v", st.Mode().Perm())
	}
	fp, _ = writeScript(dir, Shell, "echo hi", "")
	if b, _ := os.ReadFile(fp); string(b) != "echo hi" {
		t.Errorf("shell without PATH = %q", b)
	}
	for lang, ext := range map[Language]string{Python: "py", R: "R", Elixir: "exs", CSharp: "csx", Perl: "pl"} {
		fp, _ := writeScript(dir, lang, "x", "/bin")
		if filepath.Base(fp) != "script."+ext {
			t.Errorf("%s file = %s", lang, fp)
		}
		if b, _ := os.ReadFile(fp); string(b) != "x" {
			t.Errorf("%s content = %q", lang, b)
		}
	}
}

func TestOSTempDir(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	d := detectOSTempDir() // osTempDir itself may already be cached by earlier tests
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		t.Fatalf("osTempDir %q: %v", d, err)
	}
	if strings.HasPrefix(d, os.Getenv("TMPDIR")) {
		t.Errorf("osTempDir followed TMPDIR override: %s", d)
	}
}
