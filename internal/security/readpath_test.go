package security

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func realpath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// outside is the want of checkErr for a path outside every root: the error
// must be ErrOutside.
const wantOutside = "\x00outside"

func denyMessage(glob string) string {
	return "File access blocked by security policy: path matches Read deny pattern " + glob
}

// checkErr asserts CheckReadPath(path, [project]) returns nil (want == ""),
// ErrOutside (want == wantOutside) or exactly want.
func checkErr(t *testing.T, p *Policy, path, want string) {
	t.Helper()
	_, err := p.CheckReadPath(path, []string{p.projectDir})
	switch {
	case want == "" && err != nil:
		t.Errorf("CheckReadPath(%q) = %q, want nil", path, err)
	case want == wantOutside && !errors.Is(err, ErrOutside):
		t.Errorf("CheckReadPath(%q) = %v, want ErrOutside", path, err)
	case want != "" && want != wantOutside && (err == nil || err.Error() != want):
		t.Errorf("CheckReadPath(%q) = %v,\nwant %q", path, err, want)
	}
}

func TestCheckReadPathBoundary(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
	writeFile(t, filepath.Join(project, "data", "in.txt"), "x")
	writeFile(t, filepath.Join(outside, "secret.txt"), "s")
	symlink(t, filepath.Join(outside, "secret.txt"), filepath.Join(project, "escape.txt"))
	symlink(t, filepath.Join(project, "data", "in.txt"), filepath.Join(project, "alias.txt"))

	checkErr(t, p, "data/in.txt", "")
	checkErr(t, p, filepath.Join(project, "data", "in.txt"), "")
	checkErr(t, p, ".", "")
	checkErr(t, p, "not/created/yet.txt", "")
	checkErr(t, p, "alias.txt", "")
	checkErr(t, p, "data/../data/in.txt", "")

	up := "../" + filepath.Base(outside) + "/secret.txt"
	checkErr(t, p, up, wantOutside)
	abs := filepath.Join(outside, "secret.txt")
	checkErr(t, p, abs, wantOutside)
	checkErr(t, p, "/etc/passwd", wantOutside)
	checkErr(t, p, "escape.txt", wantOutside)
}

func TestCheckReadPathAllowRule(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
	writeFile(t, filepath.Join(outside, "log.txt"), "l")
	writeFile(t, filepath.Join(outside, "other", "x.txt"), "x")
	symlink(t, filepath.Join(outside, "log.txt"), filepath.Join(project, "log-link.txt"))
	writeFile(t, homeSettings(home), `{"permissions":{"allow":["Read(/`+outside+`/*.txt)"]}}`)

	checkErr(t, p, filepath.Join(outside, "log.txt"), "")
	checkErr(t, p, "../"+filepath.Base(outside)+"/log.txt", "")
	// The symlink's candidates are "log-link.txt", <project>/log-link.txt and the
	// target's realpath. The allow glob names the unresolved dir, so on macOS
	// (/var -> /private/var) only an allow rule on the realpath would admit it.
	if realpath(t, outside) == outside {
		checkErr(t, p, "log-link.txt", "")
	} else {
		checkErr(t, p, "log-link.txt", wantOutside)
	}
	// * does not cross "/", so a deeper file is still outside and not allowed.
	deep := filepath.Join(outside, "other", "x.txt")
	checkErr(t, p, deep, wantOutside)
}

func TestCheckReadPathDenyCandidates(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	realProject := realpath(t, project)
	writeFile(t, filepath.Join(project, ".env"), "e")
	writeFile(t, filepath.Join(project, "secrets", "key"), "k")
	writeFile(t, filepath.Join(project, "secrets", "real-only"), "r")
	symlink(t, filepath.Join(project, "secrets", "real-only"), filepath.Join(project, "innocent.txt"))
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)","Read(/`+project+`/secrets/key)"]}}`)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(/`+realProject+`/secrets/real-only)"]}}`)

	checkErr(t, p, ".env", denyMessage(".env"))                                       // resolved
	checkErr(t, p, "secrets/../secrets/key", denyMessage("/"+project+"/secrets/key")) // resolved
	checkErr(t, p, "innocent.txt", denyMessage("/"+realProject+"/secrets/real-only")) // realpath
	// A bare name in deny matches at any depth under the project, as in Claude
	// Code (spec §3); TS anchored it to the raw input only.
	checkErr(t, p, filepath.Join(project, ".env"), denyMessage(".env"))
}

func TestCheckReadPathDenyDarwinCaseFolding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("case folding applies on darwin only")
	}
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)","Read(**/.env)"]}}`)

	// ".ENV" resolves to <project>/.ENV, which the folded <project>/**/.env matches.
	checkErr(t, p, ".ENV", denyMessage(".env"))
	// The bare ".env" rule matches at any depth (spec §3), so it is found first.
	checkErr(t, p, filepath.Join(project, ".ENV"), denyMessage(".env"))
}

func TestCheckReadPathAllowedOutsideStillDenied(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
	writeFile(t, filepath.Join(outside, "id_rsa"), "k")
	realOutside := realpath(t, outside)
	symlink(t, filepath.Join(outside, "id_rsa"), filepath.Join(project, "notes.txt"))
	writeFile(t, homeSettings(home), `{"permissions":{"allow":["Read(/`+realOutside+`/**)"],"deny":["Read(/`+realOutside+`/id_rsa)"]}}`)

	// Boundary passes through the allow rule; deny then matches the realpath.
	checkErr(t, p, "notes.txt", denyMessage("/"+realOutside+"/id_rsa"))
}

func TestCheckReadPathNoProjectDir(t *testing.T) {
	home := t.TempDir()
	p := NewPolicy("", home)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(//etc/passwd)"]}}`)
	checkErr(t, p, "/etc/hosts", "")
	checkErr(t, p, "/etc/passwd", denyMessage("//etc/passwd"))
}

func TestCheckReadPathDarwinCaseFolding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("case folding applies on darwin only")
	}
	p, project, home, _ := newTestPolicy(t)
	writeFile(t, filepath.Join(project, "a.txt"), "a")
	outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
	writeFile(t, filepath.Join(outside, "b.txt"), "b")
	writeFile(t, homeSettings(home), `{"permissions":{"allow":["Read(/`+strings.ToUpper(outside)+`/*)"]}}`)

	checkErr(t, p, strings.ToUpper(project)+"/a.txt", "") // boundary folds case
	checkErr(t, p, filepath.Join(outside, "b.txt"), "")   // allow folds case
}

// Read rule anchors follow Claude Code's gitignore-style syntax (spec §3).
func TestReadAnchorsCC(t *testing.T) {
	t.Run("double slash is absolute", func(t *testing.T) {
		p, project, _, _ := newTestPolicy(t)
		writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(/`+project+`/abs/**)"]}}`)
		checkErr(t, p, filepath.Join(project, "abs", "a.txt"), denyMessage("/"+project+"/abs/**"))
	})
	t.Run("dot slash is project relative", func(t *testing.T) {
		p, project, _, _ := newTestPolicy(t)
		writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(./secrets/**)"]}}`)
		checkErr(t, p, "secrets/k.txt", denyMessage("./secrets/**"))
		checkErr(t, p, filepath.Join(project, "secrets", "k.txt"), denyMessage("./secrets/**"))
	})
	t.Run("tilde allow passes the boundary", func(t *testing.T) {
		p, project, home, _ := newTestPolicy(t)
		writeFile(t, sharedSettings(project), `{"permissions":{"allow":["Read(~/ok/**)"]}}`)
		checkErr(t, p, filepath.Join(home, "ok", "f.txt"), "")
	})
	t.Run("tilde deny in global settings", func(t *testing.T) {
		home := t.TempDir()
		p := NewPolicy(home, home)
		writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(~/.ssh/**)"]}}`)
		checkErr(t, p, filepath.Join(home, ".ssh", "id"), denyMessage("~/.ssh/**"))
	})
	t.Run("bare name in deny matches at any depth", func(t *testing.T) {
		p, project, _, _ := newTestPolicy(t)
		writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)"]}}`)
		checkErr(t, p, filepath.Join(project, "a", "b", ".env"), denyMessage(".env"))
	})
	t.Run("darwin folds the expanded prefix", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("case folding applies on darwin only")
		}
		home := t.TempDir()
		p := NewPolicy(home, home)
		writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(~/.SSH/**)"]}}`)
		checkErr(t, p, filepath.Join(home, ".ssh", "id"), denyMessage("~/.SSH/**"))
	})
	t.Run("single slash is base relative", func(t *testing.T) {
		p, project, _, _ := newTestPolicy(t)
		writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(`+project+`/abs/**)"]}}`)
		checkErr(t, p, filepath.Join(project, "abs", "a.txt"), "")
	})
}

// A path that does not exist yet is checked through its nearest existing
// ancestor's realpath, so a symlinked dir cannot leak a new file outside.
func TestBoundaryNonExistingViaSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	outside := t.TempDir()
	symlink(t, outside, filepath.Join(project, "link"))

	checkErr(t, p, filepath.Join(project, "link", "new.txt"), wantOutside)
	checkErr(t, p, filepath.Join(project, "sub", "new.txt"), "")
}

// A dangling symlink resolves nowhere, so it and anything below it are outside.
func TestBoundaryDanglingSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	symlink(t, filepath.Join(t.TempDir(), "missing"), filepath.Join(project, "link"))

	for _, path := range []string{filepath.Join(project, "link"), filepath.Join(project, "link", "new.txt")} {
		checkErr(t, p, path, wantOutside)
	}
	checkErr(t, p, filepath.Join(project, "sub", "new.txt"), "")
}

// An outside path is admitted by a Read() allow rule, with no root.
func TestAllowRuleAdmitsOutside(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	out := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
	writeFile(t, filepath.Join(out, "x.txt"), "x")
	path := filepath.Join(out, "x.txt")
	checkErr(t, p, path, wantOutside)
	writeFile(t, sharedSettings(project), `{"permissions":{"allow":["Read(/`+path+`)"]}}`)
	if root, err := p.CheckReadPath(path, []string{project}); root != "" || err != nil {
		t.Fatalf("CheckReadPath = %q, %v; want \"\", nil", root, err)
	}
}

// The OS follows link before "..", so <project>/link/../secret.txt reads
// <outside>/secret.txt when link points at <outside>/deep (R2).
func TestBoundaryDotDotAfterSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	outside := t.TempDir()
	realOutside := realpath(t, outside)
	writeFile(t, filepath.Join(outside, "deep", "x"), "x")
	writeFile(t, filepath.Join(outside, "secret.txt"), "s")
	symlink(t, filepath.Join(outside, "deep"), filepath.Join(project, "link"))

	for _, path := range []string{filepath.Join(project, "link") + "/../secret.txt", "link/../secret.txt"} {
		checkErr(t, p, path, wantOutside)
	}
	// With the outside allowed, a deny rule sees the real target.
	writeFile(t, sharedSettings(project), `{"permissions":{"allow":["Read(/`+realOutside+`/**)"],"deny":["Read(/`+realOutside+`/secret.txt)"]}}`)
	checkErr(t, p, "link/../secret.txt", denyMessage("/"+realOutside+"/secret.txt"))

	// Control: ".." with no link stays inside.
	writeFile(t, filepath.Join(project, "a", "y"), "y")
	writeFile(t, filepath.Join(project, "b.txt"), "b")
	checkErr(t, p, filepath.Join(project, "a")+"/../b.txt", "")
}

// When the project dir is reached through a symlink, a realpath inside the
// project is also matched in the project's own spelling (R3).
func TestDenyViaSymlinkedProjectDir(t *testing.T) {
	base, home := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(base, "real", "proj", ".env"), "e")
	symlink(t, filepath.Join(base, "real"), filepath.Join(base, "alias"))
	project := filepath.Join(base, "alias", "proj")
	symlink(t, filepath.Join(project, ".env"), filepath.Join(project, "innocent.txt"))
	p := NewPolicy(project, home)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)"]}}`)
	checkErr(t, p, "innocent.txt", denyMessage(".env"))
}

// A ".." in a Read rule is cleaned like the candidates it is matched against (R4).
func TestAllowDotDotRule(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, filepath.Join(filepath.Dir(project), "sib", "f.txt"), "f")
	writeFile(t, sharedSettings(project), `{"permissions":{"allow":["Read(../sib/**)"]}}`)
	checkErr(t, p, "../sib/f.txt", "")
}

// A deny rule that names a directory covers what is inside it, as in
// gitignore (R5). Allow rules do not get this.
func TestDenyDirectoryRule(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(secrets)","Read(keys/)"]}}`)
	checkErr(t, p, "secrets/a.pem", denyMessage("secrets"))
	checkErr(t, p, "keys/k", denyMessage("keys/"))
	checkErr(t, p, "a/keys/k", denyMessage("keys/"))
	checkErr(t, p, "secrets-old/x", "")

	p2, project2, home2, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home2), `{"permissions":{"allow":["Read(//`+filepath.Dir(project2)[1:]+`/sib)"]}}`)
	path := filepath.Join(filepath.Dir(project2), "sib", "f.txt")
	checkErr(t, p2, path, wantOutside)
}

func TestCheckReadPathRoots(t *testing.T) {
	p, _, _, _ := newTestPolicy(t)
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(b, "f.txt"), "f")
	roots := []string{a, b}
	if root, err := p.CheckReadPath(filepath.Join(b, "f.txt"), roots); root != b || err != nil {
		t.Errorf("file in b: %q, %v", root, err)
	}
	if _, err := p.CheckReadPath(filepath.Join(t.TempDir(), "f.txt"), roots); !errors.Is(err, ErrOutside) {
		t.Errorf("file in neither: %v", err)
	}
	if root, err := p.CheckReadPath(filepath.Join(a, "new", "f.txt"), roots); root != a || err != nil {
		t.Errorf("missing file under a: %q, %v", root, err)
	}
}

// A relative path joins the project dir, never the root being tried.
func TestCheckReadPathRootsRelative(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "f.txt"), "f")
	if _, err := p.CheckReadPath("f.txt", []string{other}); !errors.Is(err, ErrOutside) {
		t.Errorf("relative against another root: %v", err)
	}
	if root, err := p.CheckReadPath("f.txt", []string{other, project}); root != project || err != nil {
		t.Errorf("relative inside the project: %q, %v", root, err)
	}
}

func TestInsideRootSpellings(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "real", "f.txt"), "f")
	symlink(t, filepath.Join(tmp, "real"), filepath.Join(tmp, "ln"))
	realF := filepath.Join(realpath(t, tmp), "real", "f.txt")
	if !insideRoot(realF, filepath.Join(tmp, "ln")) {
		t.Error("a root spelled through a link does not admit the realpath")
	}
	if !insideRoot(filepath.Join(tmp, "ln", "f.txt"), realpath(t, filepath.Join(tmp, "real"))) {
		t.Error("a realpath root does not admit a path spelled through the link")
	}
	if runtime.GOOS == "darwin" {
		d, err := os.MkdirTemp("/tmp", "cmgo-roots-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(d) })
		if !insideRoot(filepath.Join(d, "x"), "/private"+d) {
			t.Errorf("%s/x is not inside /private%s", d, d)
		}
	}
}

func TestInsideRootRejectsBadRoots(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, filepath.Join(project, "rel", "dir", "f.txt"), "f")
	t.Chdir(project)
	for _, root := range []string{"", "rel/dir", filepath.Join(project, "missing")} {
		if insideRoot(filepath.Join(project, "rel", "dir", "f.txt"), root) {
			t.Errorf("root %q admits a path", root)
		}
	}
	if _, err := p.CheckReadPath(filepath.Join(project, "rel", "dir", "f.txt"), []string{""}); !errors.Is(err, ErrOutside) {
		t.Errorf(`CheckReadPath with root "": %v`, err)
	}
}

// Review Focus 4: <proj>/ln -> <outside>/x, so ln/../secret reads <outside>/secret.
func TestCheckReadPathRootsDotDotAfterSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "x", "y"), "y")
	writeFile(t, filepath.Join(out, "secret"), "s")
	symlink(t, filepath.Join(out, "x"), filepath.Join(project, "ln"))
	if _, err := p.CheckReadPath("ln/../secret", []string{project}); !errors.Is(err, ErrOutside) {
		t.Errorf("ln/../secret: %v", err)
	}
}

func TestReadDenied(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(.env)"]}}`)
	if glob, denied := p.ReadDenied(filepath.Join(project, "a", ".env")); glob != ".env" || !denied {
		t.Errorf("denied file: %q %v", glob, denied)
	}
	if glob, denied := p.ReadDenied(filepath.Join(project, "a.txt")); glob != "" || denied {
		t.Errorf("plain file: %q %v", glob, denied)
	}
}

// A bare deny rule is matched from the innermost root that holds the file, so a
// root that contains the project does not hide the project's own files.
func TestBareDenyNestedRoots(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	main := project
	wt := filepath.Join(main, ".claude", "worktrees", "x")
	writeFile(t, filepath.Join(wt, "a.txt"), "")
	writeFile(t, filepath.Join(wt, ".env"), "")
	writeFile(t, sharedSettings(wt), `{"permissions":{"deny":["Read(.claude/**)","Read(.env)"]}}`)
	p = NewPolicy(wt, p.home)
	roots := []string{wt, main}
	if _, err := p.CheckReadPath("a.txt", roots); err != nil {
		t.Errorf("the session's own file: %v", err)
	}
	for _, path := range []string{".env", filepath.Join(main, ".env")} {
		if _, err := p.CheckReadPath(path, roots); err == nil {
			t.Errorf("%s allowed", path)
		}
	}
}

// A wildcard right under "//" has no directory to resolve.
func TestReadDenyRootWildcard(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	writeFile(t, filepath.Join(project, "x.pem"), "")
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Read(//*.pem)"]}}`)
	if _, err := p.CheckReadPath("./x.pem", []string{project}); err != nil {
		t.Errorf("./x.pem: %v", err)
	}
	if _, ok := p.ReadDenied("/x.pem"); !ok {
		t.Error("/x.pem allowed")
	}
}
