package security

import (
	"path/filepath"
	"strings"
)

// expandReadGlob turns a Read(...) glob into an absolute glob, following
// Claude Code's gitignore-style anchors (spec §3), not TS, which matched the
// glob as written: "//x" is /x, "~/x" is under home, "/x" is under the
// settings file's base, "./x" and "x" are under the project. In deny, an
// un-anchored glob matches at any depth under the project. It returns "" when
// the glob cannot be anchored (an empty home or project). The result is
// cleaned, as the path candidates are, keeping a trailing "/".
func expandReadGlob(glob, base, project, home string, deny bool) string {
	g := anchorReadGlob(glob, base, project, home, deny)
	if g == "" {
		return ""
	}
	clean := filepath.Clean(g)
	if strings.HasSuffix(g, "/") && clean != "/" {
		clean += "/"
	}
	return clean
}

// realGlob is g with the dirs before its first wildcard resolved through
// symlinks, so a deny written through a link also holds at the real path.
// Dirs not made yet are kept as written below their nearest existing parent.
// shortcut: links are resolved when the settings file is read; a link made or
// moved later is seen at the next change of that file or the next start.
func realGlob(g string) string {
	prefix, rest := g, ""
	if i := strings.IndexAny(g, "*?["); i >= 0 {
		slash := strings.LastIndexByte(g[:i], '/')
		prefix, rest = g[:slash], g[slash:]
	}
	if prefix == "" { // "/*.pem": there is no directory to resolve
		return g
	}
	real, ok := realpathNearest(prefix)
	if !ok || real == prefix {
		return g
	}
	if strings.HasSuffix(prefix, "/") && !strings.HasSuffix(real, "/") {
		real += "/"
	}
	return real + rest
}

// isBare reports a glob with no anchor of its own.
func isBare(glob string) bool {
	for _, anchor := range []string{"/", "~/", "./", "../"} {
		if strings.HasPrefix(glob, anchor) {
			return false
		}
	}
	return true
}

func anchorReadGlob(glob, base, project, home string, deny bool) string {
	switch {
	case strings.HasPrefix(glob, "//"):
		return glob[1:]
	case strings.HasPrefix(glob, "~/"):
		// shortcut: a deny rule is skipped when HOME is unset; fail closed if that ever happens in practice.
		if home == "" {
			return ""
		}
		return home + glob[1:]
	case strings.HasPrefix(glob, "/"):
		if base == "" {
			return ""
		}
		return base + glob
	}
	if project == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(glob, "./"); ok {
		return project + "/" + rest
	}
	if deny && !strings.HasPrefix(glob, "**/") && !strings.HasPrefix(glob, "../") {
		return project + "/**/" + glob
	}
	return project + "/" + glob
}
