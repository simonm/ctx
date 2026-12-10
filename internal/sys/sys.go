// Package sys implements core's interfaces against the real system: umbriel,
// claude, /proc, process launch, the filesystem and the state file.
package sys

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/simonm/ctx/internal/core"
)

// Umbriel talks to the compositor through its CLI.
type Umbriel struct{}

func (Umbriel) Windows() ([]core.Window, error) {
	out, err := exec.Command("umbriel", "windows", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("umbriel windows: %w", err)
	}
	var ws []core.Window
	if err := json.Unmarshal(out, &ws); err != nil {
		return nil, fmt.Errorf("umbriel windows: %w", err)
	}
	return ws, nil
}

func (Umbriel) Focus(id string) error {
	if err := exec.Command("umbriel", "msg", "window-focus", id).Run(); err != nil {
		return fmt.Errorf("umbriel msg window-focus %s: %w", id, err)
	}
	return nil
}

// Claude lists live sessions with `claude agents --json`.
type Claude struct{}

func (Claude) Agents() ([]core.Agent, error) {
	cmd := exec.Command("claude", "agents", "--json")
	cmd.Env = CleanEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("claude agents: %w", err)
	}
	var as []core.Agent
	if err := json.Unmarshal(out, &as); err != nil {
		return nil, fmt.Errorf("claude agents: %w", err)
	}
	return as, nil
}

// Procs reads parent pids from /proc.
type Procs struct{}

func (Procs) Parent(pid int) (int, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	return parseStatPPID(string(b))
}

// parseStatPPID takes field 4 of /proc/<pid>/stat. Field 2 (comm) is in
// parentheses and may itself contain spaces and parentheses, so split after
// the last ')'.
func parseStatPPID(s string) (int, error) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, errors.New("bad stat")
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0, errors.New("bad stat")
	}
	return strconv.Atoi(f[1])
}

// CleanEnv drops every CLAUDE* variable. Launched from inside a Claude
// session, an inherited CLAUDE_CODE_CHILD_SESSION turns off transcript
// saving in any claude started below, and the session's tokens leak.
func CleanEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "CLAUDE") {
			out = append(out, kv)
		}
	}
	return out
}

// Exec launches detached: own session, no stdio, not waited for.
type Exec struct{}

func (Exec) Launch(argv []string, dir string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = CleanEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", argv[0], err)
	}
	return cmd.Process.Release()
}

// FS is the real filesystem.
type FS struct{}

func (FS) DirExists(d string) bool {
	st, err := os.Stat(d)
	return err == nil && st.IsDir()
}

// StateFile remembers the last context used.
type StateFile struct{ Path string }

// DefaultStatePath is $XDG_STATE_HOME/ctx/current.
func DefaultStatePath(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "ctx", "current")
}

func (s StateFile) LoadState() string {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s StateFile) SaveState(c string) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.Path, []byte(c+"\n"), 0o644)
}
