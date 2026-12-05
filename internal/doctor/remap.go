package doctor

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/store"
)

// PlanRemap is the remap plan for the stored project keys (upstream surface
// spec §3.4): a key whose path exists, whose dir does not directly hold a
// HEAD file (a submodule or bare repo key, decision 9) and that config.Resolve
// now keys differently. missing counts the keys whose path is gone. cmgo
// install applies the plan; the doctor only reports it.
func PlanRemap(keys []string) (m []store.Remap, missing int) {
	for _, k := range keys {
		if _, err := os.Stat(k); err != nil {
			missing++
			continue
		}
		if _, err := os.Stat(filepath.Join(k, "HEAD")); err == nil {
			continue
		}
		if id := config.Resolve(k); id.Key != k {
			m = append(m, store.Remap{Old: k, New: id.Key, Worktree: id.Worktree})
		}
	}
	return m, missing
}

// checkProjectKeys warns about stored keys an older version wrote, which
// cmgo install remaps.
func checkProjectKeys(path string) string {
	st, err := store.Open(path)
	if err != nil {
		return "[FAIL] Project keys: " + err.Error()
	}
	defer st.Close()
	keys, err := st.ProjectKeys()
	if err != nil {
		return "[FAIL] Project keys: " + err.Error()
	}
	if m, _ := PlanRemap(keys); len(m) > 0 {
		return "[WARN] Project keys: " + strconv.Itoa(len(m)) + " key(s) from older versions. Fix: run cmgo install"
	}
	return "[OK] Project keys"
}
