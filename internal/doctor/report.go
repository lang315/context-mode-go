package doctor

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/install"
)

// Report runs every check in spec §1 order and returns the text, a header
// then one line per check, and whether any line is a [FAIL].
func Report(ctx context.Context, e Env) (text string, failed bool) {
	st, serr := install.Inspect(e.SettingsPath)
	hookBin := hookBinaryPath(st, e.Binary)
	execTimeout := e.ExecTimeout
	if execTimeout <= 0 {
		execTimeout = 5 * time.Second
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	hookLine := checkHookBinary(hookBin)
	roundTrip := ""
	if !strings.HasPrefix(hookLine, "[FAIL] ") {
		roundTrip = checkHookRoundTrip(ctx, hookBin)
	}
	lines := []string{
		"cmgo doctor",
		"",
		checkVersion(ctx, e, hookBin),
		checkStorage(e.DataDir),
		checkDatabase(e.DBPath),
		checkIntegrity(e.DBPath),
		checkIndex(e.DBPath, e.ProjectKey),
		checkProjectKeys(e.DBPath),
		checkExecutor(ctx, e.Exec, execTimeout),
		checkRuntimes(e.Exec),
		checkHooks(e.SettingsPath, st, serr),
		hookLine,
		roundTrip,
		checkHookErrors(e.DataDir, now()),
		checkMCP(e.ClaudeJSONPath, e.Binary),
		checkSkills(install.Skills(e.SettingsPath)),
	}
	// Without a readable settings file there is no statusline or plugin to report.
	if serr == nil {
		lines = append(lines, checkStatusLine(st), checkTSPlugin(st))
	}
	lines = slices.DeleteFunc(lines[2:], func(l string) bool { return l == "" }) // skipped checks
	text = strings.Join(append([]string{"cmgo doctor", ""}, lines...), "\n")
	return text, strings.Contains(text, "\n[FAIL] ")
}
