package security

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeFile creates path (and its parents) with content.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newTestPolicy returns a policy over fresh project and home dirs whose
// warnings go to the returned buffer.
func newTestPolicy(t *testing.T) (p *Policy, project, home string, warn *bytes.Buffer) {
	t.Helper()
	project, home = t.TempDir(), t.TempDir()
	warn = &bytes.Buffer{}
	p = NewPolicy(project, home)
	p.warn = warn
	return p, project, home, warn
}

func localSettings(project string) string {
	return filepath.Join(project, ".claude", "settings.local.json")
}
func sharedSettings(project string) string {
	return filepath.Join(project, ".claude", "settings.json")
}
func homeSettings(home string) string { return filepath.Join(home, ".claude", "settings.json") }

func TestGlobToRegex(t *testing.T) {
	// Cases from tests/security.test.ts:49-114.
	cases := []struct {
		glob, cmd  string
		fold, want bool
	}{
		{"ls *", "ls -la", false, true},
		{"ls *", "lsof -i", false, false},
		{"ls*", "lsof -i", false, true},
		{"ls*", "ls -la", false, true},
		{"git *", `git commit -m "msg"`, false, true},
		{"* commit *", `git commit -m "msg"`, false, true},
		{"tree:*", "tree", false, true},
		{"tree:*", "tree -a", false, true},
		{"tree:*", "treemap", false, false},
		{"sudo *", "sudo apt install", false, true},
		{"sudo *", "sudoedit", false, false},
		{"rm -rf /*", "rm -rf /etc", false, true},
		{"chmod -R 777 *", "chmod -R 777 /tmp", false, true},
		{"dir *", "DIR /W", true, true},
		{"dir *", "DIR /W", false, false},
		{"echo (x)", "echo (x)", false, true},
		{"a.b", "axb", false, false},
	}
	for _, c := range cases {
		if got := globToRegex(c.glob, c.fold).MatchString(c.cmd); got != c.want {
			t.Errorf("globToRegex(%q, %v).Match(%q) = %v, want %v", c.glob, c.fold, c.cmd, got, c.want)
		}
	}
}

func TestFileGlobToRegex(t *testing.T) {
	// Cases from tests/security.test.ts:522-546.
	cases := []struct {
		glob, path string
		want       bool
	}{
		{".env", ".env", true},
		{".env", "src/.env", false},
		{"**/.env", "deep/nested/.env", true},
		{"**/.env", ".env", true},
		{"**/*credentials*", "secrets/credentials.json", true},
		{"**/*credentials*", "readme.md", false},
		{"/home/u/.ssh/**", "/home/u/.ssh/id_rsa", true},
		{"src/*.go", "src/a/b.go", false},
		{"file?.txt", "file1.txt", true},
		{"file?.txt", "file/.txt", false},
	}
	for _, c := range cases {
		if got := fileGlobToRegex(c.glob, false).MatchString(c.path); got != c.want {
			t.Errorf("fileGlobToRegex(%q).Match(%q) = %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}

func TestRulesOrderAndFiltering(t *testing.T) {
	p, project, home, warn := newTestPolicy(t)
	writeFile(t, localSettings(project), `{"permissions":{"deny":["Bash(local *)", 42, "Grep(**)", "bare"],"allow":["Bash(echo:*)"]}}`)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)"],"allow":["Read(/var/log/**)"]}}`)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(sudo *)","Read(**/*.pem)"]}}`)

	rs := p.rules()
	if len(rs) != 3 {
		t.Fatalf("got %d rule sets, want 3", len(rs))
	}
	if len(rs[0].bashDeny) != 1 || rs[0].bashDeny[0].pattern != "Bash(local *)" || len(rs[0].readAllow) != 0 {
		t.Errorf("local rules = %+v", rs[0])
	}
	if len(rs[1].readDeny) != 1 || rs[1].readDeny[0].glob != ".env" || rs[1].readAllow[0].glob != "/var/log/**" {
		t.Errorf("shared rules = %+v", rs[1])
	}
	if len(rs[2].bashDeny) != 1 || rs[2].bashDeny[0].pattern != "Bash(sudo *)" || rs[2].readDeny[0].glob != "**/*.pem" {
		t.Errorf("home rules = %+v", rs[2])
	}
	if warn.Len() != 0 {
		t.Errorf("unexpected warning: %q", warn.String())
	}
}

func TestRulesMissingFilesAreSilent(t *testing.T) {
	p, _, _, warn := newTestPolicy(t)
	if rs := p.rules(); len(rs) != 0 {
		t.Fatalf("got %d rule sets, want 0", len(rs))
	}
	if warn.Len() != 0 {
		t.Errorf("unexpected warning: %q", warn.String())
	}
}

func TestRulesMalformedJSONSkipped(t *testing.T) {
	p, project, home, warn := newTestPolicy(t)
	writeFile(t, localSettings(project), `{"permissions":{"deny":["Bash(sudo *)"`)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)

	for range 2 {
		rs := p.rules()
		if len(rs) != 1 || rs[0].bashDeny[0].pattern != "Bash(rm *)" {
			t.Fatalf("rules = %+v, want only the home file", rs)
		}
	}
	if n := strings.Count(warn.String(), "\n"); n != 1 || !strings.Contains(warn.String(), localSettings(project)) {
		t.Errorf("want one warning naming the bad file, got %q", warn.String())
	}
}

func TestRulesCacheInvalidation(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	path := homeSettings(home)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeFile(t, path, `{"permissions":{"deny":["Bash(aaaa *)"]}}`)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if got := p.rules()[0].bashDeny[0].pattern; got != "Bash(aaaa *)" {
		t.Fatalf("first read = %q", got)
	}

	// Same size and mtime: the cached rules are served without re-reading.
	writeFile(t, path, `{"permissions":{"deny":["Bash(bbbb *)"]}}`)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if got := p.rules()[0].bashDeny[0].pattern; got != "Bash(aaaa *)" {
		t.Fatalf("cache hit = %q, want stale Bash(aaaa *)", got)
	}

	// New mtime: re-parsed.
	newer := old.Add(time.Minute)
	if err := os.Chtimes(path, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := p.rules()[0].bashDeny[0].pattern; got != "Bash(bbbb *)" {
		t.Fatalf("after mtime change = %q, want Bash(bbbb *)", got)
	}

	// Deleted: dropped.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if rs := p.rules(); len(rs) != 0 {
		t.Fatalf("after delete got %d rule sets", len(rs))
	}
}

// The global settings file lives in the Claude config dir, which
// $CLAUDE_CONFIG_DIR can move away from HOME/.claude.
func TestNewPolicyDirReadsGlobalFromClaudeDir(t *testing.T) {
	project, claudeDir := t.TempDir(), filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(claudeDir, "settings.json"), `{"permissions":{"deny":["Bash(rm -rf *)"]}}`)
	p := NewPolicyDir(project, claudeDir, t.TempDir())
	p.warn = &bytes.Buffer{}
	got, _ := p.EvaluateCommand("rm -rf /x")
	if got != "deny" {
		t.Fatalf("EvaluateCommand = %q, want deny", got)
	}
}

func TestGlobToRegexCC(t *testing.T) {
	for _, c := range []struct {
		glob, cmd string
		want      bool
	}{
		{"curl http://evil*", "curl http://evil.com", true}, // C2: inner colon is literal
		{"git push origin:feature*", "git push origin:feature1", true},
		{"*host:8080*", "curl host:8080/x", true},
		{"git:push*", "git push", false}, // no longer a prefix rule
		{"tree:*", "tree", true}, {"tree:*", "tree -L 2", true}, {"tree:*", "treex", false},
		{"ls *", "ls", true}, {"ls *", "ls -la", true}, // C2b
		{"ls *", "lsof", false}, {"ls *", "ls-foo", false},
		{"sudo *", "sudo", true}, {"sudo *", "sudoedit x", false},
		{"rm *", "rm \"a\nb\"", true}, // C3: * crosses newline
		{"*secret*", "echo a\nb secret", true},
		{"echo ?", "echo a", false}, {"echo ?", "echo ?", true}, // ? stays literal
		{"* --help *", "npm --help", false}, // bare match only when the head has no other *
		{"* --help *", "npm --help x", true},
		{"ls *", "ls\n-la", false}, // " *" needs a literal space or tab
		{"rm *", "rm\t-rf /", true}, {"rm *", "rm", true}, {"rm *", "rm -rf /", true}, {"rm *", "rmdir x", false},
		{"tree:*", "tree\n-a", true}, // ":*" keeps \s
	} {
		if got := globToRegex(c.glob, false).MatchString(c.cmd); got != c.want {
			t.Errorf("globToRegex(%q).Match(%q) = %v, want %v", c.glob, c.cmd, got, c.want)
		}
	}
	if re := globToRegex("ls *", true); !re.MatchString("LS -la\nx") || re.MatchString("LS\n-la") {
		t.Error(`fold + newline: want "LS -la\nx" matched and "LS\n-la" not`)
	}
}

func TestParseSettingsBOM(t *testing.T) {
	p, _, home, warn := newTestPolicy(t)
	writeFile(t, homeSettings(home), "\xef\xbb\xbf"+`{"permissions":{"deny":["Bash(sudo *)"]}}`)
	if blocked, _ := p.CheckCommand("sudo ls"); !blocked {
		t.Error("CheckCommand(sudo ls): want blocked")
	}
	if warn.Len() != 0 {
		t.Errorf("unexpected warning: %q", warn.String())
	}
}

// A session in a linked worktree or a repo subdirectory also applies the main
// checkout's settings.local.json, never its settings.json.
func TestMainCheckoutLocalSettings(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	writeFile(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, localSettings(main), `{"permissions":{"deny":["Bash(git push *)"]}}`)
	writeFile(t, sharedSettings(main), `{"permissions":{"deny":["Bash(curl *)"]}}`)
	sub := filepath.Join(main, "sub")
	wt := filepath.Join(root, "wt")
	writeFile(t, filepath.Join(sub, "f"), "")
	entry := filepath.Join(main, ".git", "worktrees", "wt")
	writeFile(t, filepath.Join(entry, "commondir"), "../..\n")
	writeFile(t, filepath.Join(entry, "HEAD"), "ref: refs/heads/wt\n")
	writeFile(t, filepath.Join(entry, "gitdir"), filepath.Join(wt, ".git")+"\n")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+entry+"\n")
	for name, dir := range map[string]string{"subdir": sub, "worktree": wt} {
		p := NewPolicy(dir, filepath.Join(root, "h"))
		if ok, _ := p.CheckCommand("git push origin x"); !ok {
			t.Errorf("%s session: main checkout's settings.local.json not applied", name)
		}
		if ok, _ := p.CheckCommand("curl x"); ok {
			t.Errorf("%s session: main checkout's settings.json applied", name)
		}
	}
	// The home directory is not a checkout whose local settings apply elsewhere.
	if ok, _ := NewPolicy(sub, main).CheckCommand("git push origin x"); ok {
		t.Error("repo root that is home: settings.local.json applied")
	}
}

// A bare tool name matches every call. A bare allow rule is still not read: it
// would open every path.
func TestBareToolRules(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash","Read"]}}`)
	if ok, pat := p.CheckCommand("echo hi"); !ok || pat != "Bash" {
		t.Errorf(`bare "Bash" deny: %v %q`, ok, pat)
	}
	if ok, _ := p.CheckCode("python", `print("hi")`); ok {
		t.Error(`bare "Bash" deny blocked code with no command`)
	}
	if ok, _ := p.CheckCode("python", `os.system("ls")`); !ok {
		t.Error(`bare "Bash" deny allowed an embedded command`)
	}
	if _, ok := p.ReadDenied(project + "/a.txt"); !ok {
		t.Error(`bare "Read" deny: a.txt allowed`)
	}

	writeFile(t, homeSettings(home), `{"permissions":{"ask":["Bash"],"allow":["Read"]}}`)
	if pat := p.AskCommand("echo hi"); pat != "Bash" {
		t.Errorf(`bare "Bash" ask: %q`, pat)
	}
	if _, err := p.CheckReadPath("/etc/hosts", []string{project}); err != ErrOutside {
		t.Errorf(`bare "Read" allow: %v, want ErrOutside`, err)
	}
}

// A deny written through a symlinked directory also applies at the real path.
func TestReadDenyThroughLinkedDir(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "real", "key"), "")
	writeFile(t, filepath.Join(dir, "real2", "key"), "")
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(/`+filepath.Join(dir, "ln")+`/**)"]}}`)
	for _, path := range []string{"ln/key", "real/key"} {
		if _, ok := p.ReadDenied(filepath.Join(dir, path)); !ok {
			t.Errorf("%s allowed", path)
		}
	}
	if _, ok := p.ReadDenied(filepath.Join(dir, "real2", "key")); ok {
		t.Error("a sibling folder's file denied")
	}
}

// The directory a linked rule names may be made after the settings are read.
func TestReadDenyThroughLinkedDirMadeLater(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "real", "f"), "")
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(/`+filepath.Join(dir, "ln")+`/later/**)"]}}`)
	p.ReadDenied(filepath.Join(dir, "real", "f")) // loads the rules
	writeFile(t, filepath.Join(dir, "real", "later", "key"), "")
	if _, ok := p.ReadDenied(filepath.Join(dir, "real", "later", "key")); !ok {
		t.Error("real path allowed")
	}
	if _, ok := p.ReadDenied(filepath.Join(dir, "real", "f")); ok {
		t.Error("a file beside the named dir denied")
	}
}

// A submodule keeps its local settings at its own root, not beside its gitdir.
func TestSubmoduleLocalSettings(t *testing.T) {
	root := t.TempDir()
	gitdir := filepath.Join(root, "super", ".git", "modules", "sub")
	sub := filepath.Join(root, "super", "sub")
	writeFile(t, filepath.Join(gitdir, "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(sub, ".git"), "gitdir: "+gitdir+"\n")
	writeFile(t, localSettings(sub), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	writeFile(t, filepath.Join(sub, "dir", "f"), "")
	if ok, _ := NewPolicy(filepath.Join(sub, "dir"), filepath.Join(root, "h")).CheckCommand("rm x"); !ok {
		t.Error("the submodule's settings.local.json not applied")
	}
}
