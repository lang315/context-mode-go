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
	match := d.Policy.StoredReadDeny(d.localRoots())
	if match == nil {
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
			// Labels are relative to the worktree as spelled, which is known
			// only for this session's ('' is a row of an older binary).
			base := o.Worktree
			if base == "" || base == d.Cfg.Worktree {
				base = d.rootDir()
			}
			path = filepath.Join(base, path)
		}
		if glob, ok := match(path, o.Worktree); ok {
			denied[o.ID] = glob
		}
	}
	return denied, nil
}
