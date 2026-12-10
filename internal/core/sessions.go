package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/simonm/ctx/internal/config"
	"github.com/simonm/ctx/internal/sessions"
)

// Row is a session placed in a context, with its live process if it has one.
type Row struct {
	sessions.Session
	Context string
	Live    *Agent
}

// Sessions keeps the sessions that started in context ctxName ("" = all
// contexts), in the given order, and marks the live ones. A live session's
// --name, which transcripts do not always record, wins as its title.
func (r *Runner) Sessions(all []sessions.Session, ctxName string) []Row {
	live := map[string]Agent{}
	if agents, err := r.Claude.Agents(); err == nil {
		for _, ag := range agents {
			live[ag.SessionID] = ag
		}
	}
	var out []Row
	for _, s := range all {
		c := r.Cfg.Which(s.CWD)
		if ctxName != "" && c != ctxName {
			continue
		}
		row := Row{Session: s, Context: c}
		if ag, ok := live[s.ID]; ok {
			row.Live = &ag
			if ag.Name != "" {
				row.Title = ag.Name
			}
		}
		out = append(out, row)
	}
	return out
}

// Resume brings a session back: a live interactive one by focusing its
// window, a background one by attaching to it, and anything else with
// `claude --resume` in the directory it started in.
func (r *Runner) Resume(row Row) error {
	if row.Live != nil && row.Live.Kind == "interactive" {
		ws, err := r.WM.Windows()
		if err != nil {
			return err
		}
		byPID := map[int]string{}
		for _, w := range ws {
			if _, ok := byPID[w.PID]; !ok && w.PID > 0 {
				byPID[w.PID] = w.ID
			}
		}
		id, ok := r.WindowOfPID(byPID, row.Live.PID)
		if !ok {
			return fmt.Errorf("session %s is live (pid %d) but has no window", row.ID, row.Live.PID)
		}
		return r.WM.Focus(id)
	}

	a, err := r.claudeApp()
	if err != nil {
		return err
	}
	x, err := r.Resolve(row.Context)
	if err != nil {
		return err
	}
	if err := r.State.SaveState(x.Name); err != nil {
		return err
	}
	if row.CWD != "" && r.FS.DirExists(row.CWD) {
		x.Dir = row.CWD
	}
	args := []string{"--resume", row.ID}
	if row.Live != nil {
		args = []string{"attach", row.ID}
	}
	return r.launch(a, x, false, args)
}

// claudeApp is the app that finds Claude sessions: the first by name if
// the config somehow has several.
func (r *Runner) claudeApp() (config.App, error) {
	for _, name := range slices.Sorted(maps.Keys(r.Cfg.Apps)) {
		if a := r.Cfg.Apps[name]; a.Find == config.FindClaude {
			return a, nil
		}
	}
	return config.App{}, errors.New(`no app with find = "claude" in the config`)
}
