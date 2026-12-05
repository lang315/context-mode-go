package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/doctor"
	"github.com/lang315/context-mode-go/internal/install"
	"github.com/lang315/context-mode-go/internal/store"
)

// installCmd runs `cmgo install` or `cmgo uninstall` (spec §5). A usage
// error exits 2, any other error 1.
func installCmd(name string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cmgo "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var binary, hookBinary string
	var disableTS bool
	if name == "install" {
		fs.StringVar(&binary, "binary", "", "path to the cmgo binary (default: this executable)")
		fs.StringVar(&hookBinary, "hook-binary", "", "path to the cmgo-hook binary (default: cmgo-hook next to the cmgo binary)")
		fs.BoolVar(&disableTS, "disable-ts-plugin", false, "turn off an enabled context-mode TS plugin")
	}
	dryRun := fs.Bool("dry-run", false, "print the new settings file instead of writing it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "cmgo %s: unexpected argument %q\n", name, fs.Arg(0))
		return 2
	}
	if err := runInstall(name, binary, hookBinary, disableTS, *dryRun, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "cmgo: %v\n", err)
		return 1
	}
	return 0
}

func runInstall(name, binary, hookBinary string, disableTS, dryRun bool, stdout, stderr io.Writer) error {
	home := os.Getenv("HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = h
	}
	o := install.Options{
		SettingsPath:    settingsPath(home),
		ClaudeJSONPath:  claudeJSONPath(home),
		DisableTSPlugin: disableTS,
		DryRun:          dryRun,
		Stdout:          stdout,
		Stderr:          stderr,
		LookPath:        exec.LookPath,
		Run: func(name string, args ...string) error {
			c := exec.Command(name, args...)
			c.Stdout, c.Stderr = stdout, stderr
			return c.Run()
		},
	}
	if name == "uninstall" {
		return install.Uninstall(o)
	}
	var err error
	if binary == "" {
		// The hooks must keep working through a symlink that later moves.
		if binary, err = os.Executable(); err == nil {
			binary, err = filepath.EvalSymlinks(binary)
		}
	} else {
		binary, err = filepath.Abs(binary)
	}
	if err != nil {
		return err
	}
	o.Binary = binary
	// Claude Code would run a missing hook binary on every event and fail.
	if hookBinary == "" {
		hookBinary = filepath.Join(filepath.Dir(binary), "cmgo-hook")
	} else if hookBinary, err = filepath.Abs(hookBinary); err != nil {
		return err
	}
	o.HookBinary = hookBinary
	if _, err := os.Stat(o.HookBinary); err != nil && !dryRun {
		return fmt.Errorf("hook binary missing: %w (build cmd/cmgo-hook next to cmgo)", err)
	}
	if err := install.Install(o); err != nil || dryRun {
		return err
	}
	return remapKeys(stdout)
}

// remapKeys moves rows keyed by an older version's project key to the key
// config.Resolve now gives (upstream surface spec §3.4), after a backup taken
// only when there is something to move. Rows an old serve writes later are
// remapped by the next install. With no DB yet there is nothing to move.
func remapKeys(stdout io.Writer) error {
	cfg, err := config.Load(os.Getenv, os.Getwd)
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.DBPath); err != nil {
		return nil
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	keys, err := st.ProjectKeys()
	if err != nil {
		return err
	}
	m, missing := doctor.PlanRemap(keys)
	if len(m) == 0 {
		return nil
	}
	bak := cfg.DBPath + ".bak-c13-" + time.Now().UTC().Format("20060102T150405Z")
	if err := st.Backup(bak); err != nil {
		return fmt.Errorf("back up %s before the key remap: %w", cfg.DBPath, err)
	}
	fmt.Fprintf(stdout, "cmgo: backed up %s to %s\n", cfg.DBPath, bak)
	rep, err := st.RemapProjects(m)
	if err != nil {
		return fmt.Errorf("remap project keys (backup kept at %s): %w", bak, err)
	}
	line := fmt.Sprintf("cmgo: remapped %d project key(s)", rep.Keys)
	if rep.Dropped > 0 {
		line += fmt.Sprintf("; %d older duplicate source(s) deleted", rep.Dropped)
	}
	if missing > 0 {
		line += fmt.Sprintf("; %d key(s) left as they are (path gone)", missing)
	}
	_, err = fmt.Fprintln(stdout, line)
	return err
}

// claudeConfigDir is $CLAUDE_CONFIG_DIR ("~" expanded), else ~/.claude.
func claudeConfigDir(home string) string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	switch {
	case dir == "":
		dir = filepath.Join(home, ".claude")
	case dir == "~" || strings.HasPrefix(dir, "~/"):
		dir = filepath.Join(home, dir[1:])
	}
	return dir
}

// settingsPath is settings.json in the Claude config dir.
func settingsPath(home string) string {
	return filepath.Join(claudeConfigDir(home), "settings.json")
}

// claudeJSONPath is where Claude Code keeps the user-scope MCP servers; see
// config.ClaudeJSONPath.
func claudeJSONPath(home string) string {
	return config.ClaudeJSONPath(os.Getenv, home, claudeConfigDir(home))
}
