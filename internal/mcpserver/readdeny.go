package mcpserver

import (
	"path/filepath"
	"strings"
)

// generatedLabels start the labels that name no file.
var generatedLabels = []string{"ctx_execute:", "ctx_batch:", "bash:", "http://", "https://"}

// deniedSources maps each stored source a Read deny rule covers now to that
// rule's glob: its label, taken as a path in the source's worktree. A file
// stored under a custom label cannot be traced. With no Read deny rule it does
// no work.
func (d *Deps) deniedSources(project string) (map[int64]string, error) {
	if !d.Policy.HasReadDeny() {
		return nil, nil
	}
	origins, err := d.Store.SourceOrigins(project)
	if err != nil {
		return nil, err
	}
	denied := map[int64]string{}
next:
	for _, o := range origins {
		for _, p := range generatedLabels {
			if strings.HasPrefix(o.Label, p) {
				continue next
			}
		}
		path := filepath.FromSlash(o.Label)
		if !filepath.IsAbs(path) {
			base := o.Worktree
			if base == "" { // a row of an older binary
				base = d.rootDir()
			}
			path = filepath.Join(base, path)
		}
		// Every stored file was once inside a root, which may be gone now, so
		// an un-anchored rule covers it wherever it is.
		if glob, ok := d.Policy.ReadDenied(path, string(filepath.Separator)); ok {
			denied[o.ID] = glob
		}
	}
	return denied, nil
}
