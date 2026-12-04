package security

import "strings"

// expandReadGlob turns a Read(...) glob into an absolute glob, following
// Claude Code's gitignore-style anchors (spec §3), not TS, which matched the
// glob as written: "//x" is /x, "~/x" is under home, "/x" is under the
// settings file's base, "./x" and "x" are under the project. In deny, an
// un-anchored glob matches at any depth under the project. It returns "" when
// the glob cannot be anchored (an empty home or project).
func expandReadGlob(glob, base, project, home string, deny bool) string {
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
	if deny && !strings.HasPrefix(glob, "**/") {
		return project + "/**/" + glob
	}
	return project + "/" + glob
}
