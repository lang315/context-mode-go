package main

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// installEnv points HOME at a temp dir and PATH at a dir holding only a fake
// claude that logs its arguments, so no test reaches the real ~/.claude.
func installEnv(t *testing.T) (home, claudeLog string) {
	t.Helper()
	home = t.TempDir()
	bin := t.TempDir()
	claudeLog = filepath.Join(bin, "claude.log")
	script := "#!/bin/sh\necho \"$@\" >> '" + claudeLog + "'\necho fake-claude-out\necho fake-claude-err >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CMGO_DIR", "") // install remaps keys in the DB: never the live one
	t.Setenv("PATH", bin)
	return home, claudeLog
}

// fakeBinaries makes a dir holding cmgo and cmgo-hook and returns cmgo's path.
func fakeBinaries(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"cmgo", "cmgo-hook"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "cmgo")
}

func runCmd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestInstallAndUninstall(t *testing.T) {
	home, claudeLog := installEnv(t)
	cmgo := fakeBinaries(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	code, out, errs := runCmd(t, "install", "--binary", cmgo)
	if code != 0 || !strings.Contains(out, "cmgo: wrote "+settings) || !strings.Contains(out, "fake-claude-out") || !strings.Contains(errs, "fake-claude-err") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	b, _ := os.ReadFile(settings)
	if !strings.Contains(string(b), `"command": "`+cmgo+`-hook pretooluse"`) {
		t.Fatalf("settings:\n%s", b)
	}
	// claude.json now says cmgo is registered, as claude mcp add would leave it.
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"cmgo":{}}}`), 0o644)
	if code, out, errs := runCmd(t, "uninstall"); code != 0 {
		t.Fatalf("uninstall: exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if b, _ := os.ReadFile(settings); strings.Contains(string(b), "cmgo") {
		t.Fatalf("settings after uninstall:\n%s", b)
	}
	log, _ := os.ReadFile(claudeLog)
	want := "mcp add --scope user cmgo -- " + cmgo + " serve\nmcp remove --scope user cmgo\n"
	if string(log) != want {
		t.Fatalf("claude calls %q, want %q", log, want)
	}
}

func TestInstallConfigDirAndNoClaude(t *testing.T) {
	home, _ := installEnv(t)
	cmgo := fakeBinaries(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "~/cfg")
	t.Setenv("PATH", t.TempDir()) // no claude on PATH: print the command
	code, out, errs := runCmd(t, "install", "--binary", cmgo)
	settings := filepath.Join(home, "cfg", "settings.json")
	if code != 0 || !strings.Contains(out, "cmgo: wrote "+settings) ||
		!strings.Contains(out, "run: claude mcp add --scope user cmgo -- "+cmgo+" serve\n") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
}

// A dry run needs no cmgo-hook on disk: it only shows the file.
func TestInstallDefaultBinaryDryRun(t *testing.T) {
	home, claudeLog := installEnv(t)
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	code, out, errs := runCmd(t, "install", "--dry-run")
	if code != 0 || !strings.Contains(out, filepath.Join(filepath.Dir(exe), "cmgo-hook")+` sessionstart`) {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("dry run wrote the settings file")
	}
	if _, err := os.Stat(claudeLog); err == nil {
		t.Fatal("dry run ran claude")
	}
}

func TestInstallErrors(t *testing.T) {
	home, claudeLog := installEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	alone := filepath.Join(t.TempDir(), "cmgo") // no cmgo-hook next to it
	if code, _, errs := runCmd(t, "install", "--binary", alone); code != 1 || !strings.HasPrefix(errs, "cmgo: hook binary missing: ") {
		t.Fatalf("no cmgo-hook: exit %d, stderr %q", code, errs)
	}
	if _, err := os.Stat(settings); err == nil {
		t.Fatal("settings written without cmgo-hook")
	}
	if _, err := os.Stat(claudeLog); err == nil {
		t.Fatal("claude ran without cmgo-hook")
	}
	os.MkdirAll(filepath.Dir(settings), 0o755)
	os.WriteFile(settings, []byte("{not json"), 0o644)
	if code, _, errs := runCmd(t, "install", "--binary", fakeBinaries(t)); code != 1 || !strings.HasPrefix(errs, "cmgo: parse ") {
		t.Fatalf("unparseable: exit %d, stderr %q", code, errs)
	}
	if b, _ := os.ReadFile(settings); string(b) != "{not json" {
		t.Fatalf("settings changed: %q", b)
	}
	if code, _, _ := runCmd(t, "install", "--nope"); code != 2 {
		t.Fatalf("bad flag: exit %d", code)
	}
	if code, _, _ := runCmd(t, "uninstall", "--binary", "/x"); code != 2 {
		t.Fatalf("uninstall --binary: exit %d", code)
	}
	if code, _, _ := runCmd(t, "install", "extra"); code != 2 {
		t.Fatalf("extra argument: exit %d", code)
	}
}

// Claude Code keeps .claude.json inside $CLAUDE_CONFIG_DIR when that is set,
// so the registration check must read it there.
func TestInstallReadsClaudeJSONFromConfigDir(t *testing.T) {
	home, claudeLog := installEnv(t)
	cmgo := fakeBinaries(t)
	registered := `{"mcpServers":{"cmgo":{"command":"` + cmgo + `","args":["serve"]}}}`

	cfg := filepath.Join(t.TempDir(), "cfg")
	os.MkdirAll(cfg, 0o755)
	os.WriteFile(filepath.Join(cfg, ".claude.json"), []byte(registered), 0o644)
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if code, out, errs := runCmd(t, "install", "--binary", cmgo); code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if log, err := os.ReadFile(claudeLog); err == nil {
		t.Fatalf("registered in $CLAUDE_CONFIG_DIR/.claude.json, but claude ran: %q", log)
	}

	// "~" expands like it does for settings.json.
	os.MkdirAll(filepath.Join(home, "cfg2"), 0o755)
	os.WriteFile(filepath.Join(home, "cfg2", ".claude.json"), []byte(registered), 0o644)
	t.Setenv("CLAUDE_CONFIG_DIR", "~/cfg2")
	if code, out, errs := runCmd(t, "install", "--binary", cmgo); code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if log, err := os.ReadFile(claudeLog); err == nil {
		t.Fatalf("registered in ~/cfg2/.claude.json, but claude ran: %q", log)
	}
}

func TestInstallReadsClaudeJSONFromHome(t *testing.T) {
	home, claudeLog := installEnv(t)
	cmgo := fakeBinaries(t)
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"cmgo":{"command":"`+cmgo+`","args":["serve"]}}}`), 0o644)
	if code, out, errs := runCmd(t, "install", "--binary", cmgo); code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if log, err := os.ReadFile(claudeLog); err == nil {
		t.Fatalf("registered in ~/.claude.json, but claude ran: %q", log)
	}
}

func TestInstallHookBinaryFlag(t *testing.T) {
	home, _ := installEnv(t)
	cmgo := fakeBinaries(t)
	settings := filepath.Join(home, ".claude", "settings.json")

	// An explicit hook binary anywhere replaces the one next to cmgo.
	hook := filepath.Join(t.TempDir(), "my-hook")
	os.WriteFile(hook, []byte("#!/bin/sh\n"), 0o755)
	if code, out, errs := runCmd(t, "install", "--binary", cmgo, "--hook-binary", hook); code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	b, _ := os.ReadFile(settings)
	if !strings.Contains(string(b), `"command": "`+hook+` pretooluse"`) || strings.Contains(string(b), cmgo+"-hook") {
		t.Fatalf("settings:\n%s", b)
	}

	// A relative path is made absolute, like --binary.
	t.Chdir(filepath.Dir(hook))
	os.Remove(settings)
	if code, out, errs := runCmd(t, "install", "--binary", cmgo, "--hook-binary", "my-hook"); code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	want, _ := filepath.EvalSymlinks(hook) // t.Chdir resolves /var -> /private/var on macOS
	b, _ = os.ReadFile(settings)
	if !strings.Contains(string(b), `"command": "`+hook+` pretooluse"`) && !strings.Contains(string(b), `"command": "`+want+` pretooluse"`) {
		t.Fatalf("relative --hook-binary not made absolute:\n%s", b)
	}
}

func TestInstallHookBinaryMustExist(t *testing.T) {
	home, claudeLog := installEnv(t)
	cmgo := fakeBinaries(t) // has a cmgo-hook next to it, which must not be used instead
	missing := filepath.Join(t.TempDir(), "nope")
	code, _, errs := runCmd(t, "install", "--binary", cmgo, "--hook-binary", missing)
	if code != 1 || !strings.HasPrefix(errs, "cmgo: hook binary missing: ") {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("settings written")
	}
	if _, err := os.Stat(claudeLog); err == nil {
		t.Fatal("claude ran")
	}
	// A dry run only shows the file, so it needs no binary on disk.
	if code, out, _ := runCmd(t, "install", "--dry-run", "--binary", cmgo, "--hook-binary", missing); code != 0 || !strings.Contains(out, missing+" pretooluse") {
		t.Fatalf("dry run: exit %d, stdout %q", code, out)
	}
	if code, _, _ := runCmd(t, "uninstall", "--hook-binary", missing); code != 2 {
		t.Fatalf("uninstall --hook-binary: exit %d", code)
	}
}

// remapFixture sets a scratch CMGO_DIR and a repo r with subdir r/a, and seeds
// the DB with a row keyed N(r/a) (the old cwd key) and one keyed by a gone path.
func remapFixture(t *testing.T) (db, oldKey, repoKey string) {
	t.Helper()
	installEnv(t)
	dir := filepath.Join(t.TempDir(), "cmgo")
	t.Setenv("CMGO_DIR", dir)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "r", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "r", ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "r", "a"), 0o755)
	real, err := filepath.EvalSymlinks(filepath.Join(root, "r"))
	if err != nil {
		t.Fatal(err)
	}
	db = filepath.Join(dir, "cmgo.db")
	oldKey = config.NormalizeProject(filepath.Join(root, "r", "a"))
	seedKeys(t, db, "x", oldKey, "/gone/remap/path")
	return db, oldKey, config.NormalizeProject(real)
}

func seedKeys(t *testing.T, db, label string, keys ...string) {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, k := range keys {
		if _, err := st.Index(store.Key{Project: k, Worktree: k}, label, []store.Chunk{{Title: "T", Content: "c"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func storedKeys(t *testing.T, db string) string {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	keys, err := st.ProjectKeys()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(keys, ",")
}

func backups(t *testing.T, db string) int {
	t.Helper()
	m, _ := filepath.Glob(db + ".bak-c13-*")
	return len(m)
}

var backupLine = regexp.MustCompile(`cmgo: backed up (\S+) to (\S+\.bak-c13-\d{8}T\d{6}Z)\n`)

func TestInstallRemap(t *testing.T) {
	db, oldKey, repoKey := remapFixture(t)
	code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t))
	m := backupLine.FindStringSubmatch(out)
	if code != 0 || m == nil || m[1] != db || !strings.HasPrefix(m[2], db+".bak-c13-") ||
		!strings.Contains(out, "cmgo: remapped 1 project key(s); 1 key(s) left as they are (path gone)\n") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if got := storedKeys(t, db); got != "/gone/remap/path,"+repoKey {
		t.Fatalf("keys %q (old %q)", got, oldKey)
	}
	if storedKeys(t, m[2]) != "/gone/remap/path,"+oldKey {
		t.Fatal("backup does not hold the old keys")
	}
}

func TestRemapAgainAfterOldWrites(t *testing.T) {
	db, oldKey, repoKey := remapFixture(t)
	cmgo := fakeBinaries(t)
	runCmd(t, "install", "--binary", cmgo)
	code, out, _ := runCmd(t, "install", "--binary", cmgo)
	if code != 0 || strings.Contains(out, "backed up") || strings.Contains(out, "remapped") || backups(t, db) != 1 {
		t.Fatalf("second run: exit %d, %d backups\n%s", code, backups(t, db), out)
	}
	seedKeys(t, db, "y", oldKey)        // an old serve still writes the old key
	time.Sleep(1100 * time.Millisecond) // the backup name has second resolution
	code, out, _ = runCmd(t, "install", "--binary", cmgo)
	if code != 0 || !strings.Contains(out, "cmgo: remapped 1 project key(s)") || backups(t, db) != 2 {
		t.Fatalf("third run: exit %d, %d backups\n%s", code, backups(t, db), out)
	}
	if got := storedKeys(t, db); got != "/gone/remap/path,"+repoKey {
		t.Fatalf("keys %q", got)
	}
}

func TestInstallRemapReportsDropped(t *testing.T) {
	db, _, repoKey := remapFixture(t)
	seedKeys(t, db, "x", repoKey) // the same label already under the new key
	code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t))
	want := "cmgo: remapped 1 project key(s); 1 older duplicate source(s) deleted; 1 key(s) left as they are (path gone)\n"
	if code != 0 || !strings.Contains(out, want) {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
}

var (
	sparseOnce sync.Once
	sparseDir  string // holds the template, removed by TestMain
	sparseErr  error
)

// buildSparse writes a DB where most pages are free: 30 sources of about
// 4 KB, 24 purged, both FTS indexes optimized.
func buildSparse(db string) error {
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 30; i++ {
		var words []string
		for len(words) < 600 {
			b := make([]byte, 6)
			for j := range b {
				b[j] = byte('a' + rnd.Intn(26))
			}
			words = append(words, string(b))
		}
		if _, err := st.Index(store.Key{Project: "/p", Worktree: "/p"}, fmt.Sprintf("src%03d", i), []store.Chunk{{Title: "t", Content: strings.Join(words, " ")}}); err != nil {
			return err
		}
	}
	for i := 0; i < 24; i++ {
		if _, err := st.PurgeSource("/p", fmt.Sprintf("src%03d", i)); err != nil {
			return err
		}
	}
	st.Close()
	raw, err := driver.Open("file:"+db, fts5.Register)
	if err != nil {
		return err
	}
	defer raw.Close()
	for _, q := range []string{
		"INSERT INTO chunks (chunks) VALUES ('optimize')",
		"INSERT INTO chunks_trigram (chunks_trigram) VALUES ('optimize')",
		"PRAGMA wal_checkpoint(TRUNCATE)",
	} {
		if _, err := raw.Exec(q); err != nil {
			return err
		}
	}
	var free, pages int
	raw.QueryRow("PRAGMA freelist_count").Scan(&free)
	raw.QueryRow("PRAGMA page_count").Scan(&pages)
	if free*4 < pages {
		return fmt.Errorf("not sparse: %d free of %d pages", free, pages)
	}
	return nil
}

// sparseInstallDB puts a copy of the sparse template under the scratch
// CMGO_DIR; the template is built once per test run.
func sparseInstallDB(t *testing.T) (db string) {
	t.Helper()
	installEnv(t)
	sparseOnce.Do(func() {
		if sparseDir, sparseErr = os.MkdirTemp("", "cmgo-sparse-"); sparseErr == nil {
			sparseErr = buildSparse(filepath.Join(sparseDir, "cmgo.db"))
		}
	})
	if sparseErr != nil {
		t.Fatal(sparseErr)
	}
	b, err := os.ReadFile(filepath.Join(sparseDir, "cmgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "cmgo")
	t.Setenv("CMGO_DIR", dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db = filepath.Join(dir, "cmgo.db")
	if err := os.WriteFile(db, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return db
}

var compactedLine = regexp.MustCompile(`(?m)^cmgo: compacted \S+: [0-9.]+ MB -> [0-9.]+ MB$`)

func TestInstallCompacts(t *testing.T) {
	db := sparseInstallDB(t)
	before := fileSize(t, db)
	code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t))
	if code != 0 || !compactedLine.MatchString(out) || strings.Contains(out, "compaction skipped") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	if after := fileSize(t, db); after >= before {
		t.Errorf("cmgo.db %d -> %d bytes, want smaller", before, after)
	}
	// Dense now: a second install prints nothing about compaction.
	if code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t)); code != 0 || strings.Contains(out, "compact") {
		t.Fatalf("second install: exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
}

func TestInstallCompactSkippedWhenBusy(t *testing.T) {
	db := sparseInstallDB(t)
	raw, err := driver.Open("file:"+db, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO meta (key, value) VALUES ('held', '1')"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t))
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("install took %v", d)
	}
	if code != 0 || !strings.Contains(out, "cmgo: compaction skipped (") || !strings.Contains(out, "); run cmgo install again after closing Claude Code sessions\n") || compactedLine.MatchString(out) {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

var walBusyLine = regexp.MustCompile(`(?m)^cmgo: compacted \S+: ([0-9.]+) MB -> ([0-9.]+) MB \(WAL shrinks at the next checkpoint\)$`)

// A read transaction does not stop VACUUM but keeps the WAL from truncating:
// the line says so, and its after-size is the DB file alone.
func TestInstallCompactReaderKeepsWAL(t *testing.T) {
	db := sparseInstallDB(t)
	raw, err := driver.Open("file:"+db, fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM sources").Scan(&n); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runCmd(t, "install", "--binary", fakeBinaries(t))
	m := walBusyLine.FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}
	before, _ := strconv.ParseFloat(m[1], 64)
	after, _ := strconv.ParseFloat(m[2], 64)
	if after > before {
		t.Errorf("after %.1f MB is larger than before %.1f MB", after, before)
	}
}
