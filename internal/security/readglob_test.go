package security

import "testing"

func TestExpandReadGlob(t *testing.T) {
	for _, c := range []struct {
		glob    string
		deny    bool
		project string
		want    string
	}{
		{"//abs/**", true, "/P", "/abs/**"},
		{"~/.ssh/**", true, "/P", "/H/.ssh/**"},
		{"/x/**", true, "/P", "/B/x/**"},
		{"./secrets/**", true, "/P", "/P/secrets/**"},
		{".env", true, "/P", "/P/**/.env"},
		{"src/**", true, "/P", "/P/**/src/**"},
		{"**/.env*", true, "/P", "/P/**/.env*"},
		{"src/**", false, "/P", "/P/src/**"},
		{"*", false, "/P", "/P/*"},
		{".env", true, "", ""},
	} {
		if got := expandReadGlob(c.glob, "/B", c.project, "/H", c.deny); got != c.want {
			t.Errorf("expandReadGlob(%q, deny=%v, project=%q) = %q, want %q", c.glob, c.deny, c.project, got, c.want)
		}
	}
}
