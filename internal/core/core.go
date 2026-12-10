// Package core holds ctx's behaviour: which context is current, and how an
// app is raised or launched in a context. Everything it touches outside the
// process (compositor, claude, /proc, exec, filesystem, state file) comes in
// through small interfaces so it can be tested with fakes.
package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/simonm/ctx/internal/config"
)

// Window is a toplevel as the compositor reports it.
type Window struct {
	ID      string `json:"id"`
	AppID   string `json:"app_id"`
	PID     int    `json:"pid"`
	Focused bool   `json:"focused"` // per workspace: one per workspace is true
	Active  bool   `json:"active"`  // the one window with keyboard focus
	Title   string `json:"title"`
}

// Agent is a live Claude Code session from `claude agents --json`.
type Agent struct {
	PID       int    `json:"pid"`
	CWD       string `json:"cwd"`
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Status    string `json:"status"`
}

type WM interface {
	Windows() ([]Window, error)
	Focus(id string) error
}

type Claude interface{ Agents() ([]Agent, error) }

type Procs interface{ Parent(pid int) (int, error) }

type Exec interface {
	// Launch starts argv detached in dir, without CLAUDE* in its env.
	Launch(argv []string, dir string) error
}

type FS interface{ DirExists(dir string) bool }

type State interface {
	LoadState() string
	SaveState(context string) error
}

// Runner carries the config and the outside world.
type Runner struct {
	Cfg    *config.Config
	Home   string
	WM     WM
	Claude Claude
	Procs  Procs
	Exec   Exec
	FS     FS
	State  State
}

// ContextOfAppID returns the context named by an app_id's "@ctx" suffix, if
// it is a defined context.
func (r *Runner) ContextOfAppID(appID string) (string, bool) {
	i := strings.LastIndexByte(appID, '@')
	if i < 0 {
		return "", false
	}
	c := appID[i+1:]
	_, ok := r.Cfg.Context(c)
	return c, ok
}

// Current is the context of the active window, else the last one used,
// else the default.
func (r *Runner) Current() string {
	if ws, err := r.WM.Windows(); err == nil {
		for _, w := range ws {
			if w.Active {
				if c, ok := r.ContextOfAppID(w.AppID); ok {
					return c
				}
				break
			}
		}
	}
	if c := r.State.LoadState(); c != "" {
		if _, ok := r.Cfg.Context(c); ok {
			return c
		}
	}
	return r.Cfg.Default
}

// SetCurrent records name as the last used context, the fallback for
// Current when the active window has none (the noctalia bar calls this as
// focus moves, so the bar and ctx agree).
func (r *Runner) SetCurrent(name string) error {
	if _, ok := r.Cfg.Context(name); !ok {
		return fmt.Errorf("unknown context %q (have: %s)", name, strings.Join(r.Cfg.Names(), ", "))
	}
	return r.State.SaveState(name)
}

// Resolve turns "" into the current context and checks the name.
func (r *Runner) Resolve(name string) (config.Context, error) {
	if name == "" {
		name = r.Current()
	}
	x, ok := r.Cfg.Context(name)
	if !ok {
		return x, fmt.Errorf("unknown context %q (have: %s)", name, strings.Join(r.Cfg.Names(), ", "))
	}
	return x, nil
}

// Open raises the next window of app in context ctxName ("" = current),
// cycling, or launches one when there is none. newWindow, or any args,
// always launch.
func (r *Runner) Open(app, ctxName string, newWindow bool, args []string) error {
	a, ok := r.Cfg.Apps[app]
	if !ok {
		names := slices.Sorted(maps.Keys(r.Cfg.Apps))
		return fmt.Errorf("unknown app %q (have: %s)", app, strings.Join(names, ", "))
	}
	x, err := r.Resolve(ctxName)
	if err != nil {
		return err
	}
	if a.AppID == "" {
		// Shared apps say nothing about the context; don't let them move it.
		if err := r.State.SaveState(x.Name); err != nil {
			return err
		}
	}
	if !newWindow && len(args) == 0 {
		raised, err := r.raise(a, x)
		if err != nil {
			return err
		}
		if raised {
			return nil
		}
	}
	return r.launch(a, x, newWindow, args)
}

func (r *Runner) raise(a config.App, x config.Context) (bool, error) {
	ws, err := r.WM.Windows()
	if err != nil {
		return false, err
	}
	var ids []string
	if a.Find == config.FindClaude {
		ids = r.claudeWindows(ws, x.Name)
	} else {
		want := r.Cfg.WindowID(a, x)
		for _, w := range ws {
			if w.AppID == want {
				ids = append(ids, w.ID)
			}
		}
	}
	next, ok := NextWindow(ws, ids)
	if !ok {
		return false, nil
	}
	return true, r.WM.Focus(next)
}

// claudeWindows finds the windows of live interactive Claude sessions whose
// cwd is in context c: walk up from each claude pid to a window's pid.
func (r *Runner) claudeWindows(ws []Window, c string) []string {
	agents, err := r.Claude.Agents()
	if err != nil {
		return nil
	}
	byPID := map[int]string{}
	for _, w := range ws {
		if _, ok := byPID[w.PID]; !ok && w.PID > 0 {
			byPID[w.PID] = w.ID
		}
	}
	var ids []string
	for _, ag := range agents {
		if ag.Kind != "interactive" || r.Cfg.Which(ag.CWD) != c {
			continue
		}
		if id, ok := r.WindowOfPID(byPID, ag.PID); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// WindowOfPID walks pid's ancestors until one owns a window.
func (r *Runner) WindowOfPID(byPID map[int]string, pid int) (string, bool) {
	for p, n := pid, 0; p > 1 && n < 64; n++ {
		if id, ok := byPID[p]; ok {
			return id, true
		}
		var err error
		if p, err = r.Procs.Parent(p); err != nil {
			return "", false
		}
	}
	return "", false
}

func (r *Runner) launch(a config.App, x config.Context, newWindow bool, args []string) error {
	if !r.FS.DirExists(x.Dir) {
		x.Dir = r.Home
	}
	return r.Exec.Launch(r.Cfg.Command(a, x, newWindow, args), x.Dir)
}

// NextWindow picks the window after the active one among ids, cycling; the
// first when none of them is active.
func NextWindow(ws []Window, ids []string) (string, bool) {
	if len(ids) == 0 {
		return "", false
	}
	focused := ""
	for _, w := range ws {
		if w.Active {
			focused = w.ID
			break
		}
	}
	for i, id := range ids {
		if id == focused {
			return ids[(i+1)%len(ids)], true
		}
	}
	return ids[0], true
}
