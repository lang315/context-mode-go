package security

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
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

func boundaryMessage(path, project string) string {
	rule := "/" + resolveIn(project, path)
	return `File access blocked: "` + path + `" resolves outside the project root (` + project +
		`). context-mode confines ctx_execute's file argument to the workspace so it cannot be used to bypass ` +
		`the host's sandbox/permission controls (issue #852). To intentionally process a file outside ` +
		`the project, add a host allow rule, e.g. "permissions": { "allow": ["Read(` + rule + `)"] } in your settings.`
}

func denyMessage(glob string) string {
	return "File access blocked by security policy: path matches Read deny pattern " + glob
}

// checkErr asserts CheckReadPath(path) returns nil (want == "") or exactly want.
func checkErr(t *testing.T, p *Policy, path, want string) {
	t.Helper()
	err := p.CheckReadPath(path)
	switch {
	case want == "" && err != nil:
		t.Errorf("CheckReadPath(%q) = %q, want nil", path, err)
	case want != "" && (err == nil || err.Error() != want):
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
	checkErr(t, p, up, boundaryMessage(up, project))
	abs := filepath.Join(outside, "secret.txt")
	checkErr(t, p, abs, boundaryMessage(abs, project))
	checkErr(t, p, "/etc/passwd", boundaryMessage("/etc/passwd", project))
	checkErr(t, p, "escape.txt", boundaryMessage("escape.txt", project))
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
		checkErr(t, p, "log-link.txt", boundaryMessage("log-link.txt", project))
	}
	// * does not cross "/", so a deeper file is still outside and not allowed.
	deep := filepath.Join(outside, "other", "x.txt")
	checkErr(t, p, deep, boundaryMessage(deep, project))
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

	path := filepath.Join(project, "link", "new.txt")
	if err := p.CheckReadPath(path); err == nil || !strings.HasPrefix(err.Error(), `File access blocked: "`) {
		t.Errorf("CheckReadPath(%q) = %v, want boundary error", path, err)
	}
	checkErr(t, p, filepath.Join(project, "sub", "new.txt"), "")
}

// A dangling symlink resolves nowhere, so it and anything below it are outside.
func TestBoundaryDanglingSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	symlink(t, filepath.Join(t.TempDir(), "missing"), filepath.Join(project, "link"))

	for _, path := range []string{filepath.Join(project, "link"), filepath.Join(project, "link", "new.txt")} {
		checkErr(t, p, path, boundaryMessage(path, project))
	}
	checkErr(t, p, filepath.Join(project, "sub", "new.txt"), "")
}

// The allow rule the boundary error suggests must admit the path when
// written to settings as is (R1).
func TestBoundaryAdviceWorks(t *testing.T) {
	re := regexp.MustCompile(`"allow": \["(Read\(.*\))"\]`)
	for _, rel := range []bool{false, true} {
		p, project, _, _ := newTestPolicy(t)
		outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project))
		writeFile(t, filepath.Join(outside, "x.txt"), "x")
		path := filepath.Join(outside, "x.txt")
		if rel {
			path = "../" + filepath.Base(outside) + "/x.txt"
		}
		err := p.CheckReadPath(path)
		if err == nil {
			t.Fatalf("CheckReadPath(%q) = nil, want boundary error", path)
		}
		m := re.FindStringSubmatch(err.Error())
		if m == nil {
			t.Fatalf("no suggested rule in %q", err)
		}
		writeFile(t, sharedSettings(project), `{"permissions":{"allow":[`+strconv.Quote(m[1])+`]}}`)
		checkErr(t, p, path, "")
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
		checkErr(t, p, path, boundaryMessage(path, project))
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
	checkErr(t, p2, path, boundaryMessage(path, project2))
}
