// Command ctx raises or launches per-context apps under umbriel.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/simonm/ctx/internal/cli"
	"github.com/simonm/ctx/internal/config"
	"github.com/simonm/ctx/internal/core"
	"github.com/simonm/ctx/internal/sys"
	"github.com/simonm/ctx/internal/upgrade"
)

// Set by the release build.
var version, commit = "dev", ""

func main() {
	c, err := cli.Parse(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "ctx: %v\n\n%s", err, cli.Usage)
		os.Exit(2)
	}
	if c.Verb == "help" {
		fmt.Print(cli.Usage)
		return
	}
	switch c.Verb {
	case "version":
		fmt.Println("ctx", version, commit)
		return
	case "upgrade":
		if err := upgradeSelf(c.Check); err != nil {
			report(err)
			os.Exit(1)
		}
		return
	}
	if err := run(c); err != nil {
		report(err)
		os.Exit(1)
	}
}

func run(c cli.Cmd) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.DefaultPath(home), home)
	if err != nil {
		return err
	}
	r := &core.Runner{
		Cfg: cfg, Home: home,
		WM: sys.Umbriel{}, Claude: sys.Claude{}, Procs: sys.Procs{},
		Exec: sys.Exec{}, FS: sys.FS{},
		State: sys.StateFile{Path: sys.DefaultStatePath(home)},
	}

	switch c.Verb {
	case "open", "new":
		return r.Open(c.App, c.Context, c.Verb == "new", c.Args)
	case "pick":
		name, err := pick(cfg.Names())
		if err != nil || name == "" {
			return err
		}
		return r.Open(c.App, name, false, nil)
	case "current":
		fmt.Println(r.Current())
	case "which":
		dir := "."
		if len(c.Args) == 1 {
			dir = c.Args[0]
		}
		fmt.Println(cfg.Which(resolve(dir)))
	case "list":
		return list(cfg, c.JSON)
	case "gen":
		fmt.Print(cli.GenUmbriel(cfg))
	case "sessions":
		return errors.New("sessions: not implemented yet")
	}
	return nil
}

func upgradeSelf(check bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	_, err = upgrade.Run(upgrade.Options{
		API: "https://api.github.com", Repo: "simonm/ctx",
		Current: version, Exe: exe, OS: runtime.GOOS, Arch: runtime.GOARCH,
		CheckOnly: check, Client: &http.Client{Timeout: 60 * time.Second}, Out: os.Stdout,
	})
	return err
}

// resolve makes dir absolute and resolves symlinks where it exists.
func resolve(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// pick asks fuzzel for a context. Empty name: cancelled.
func pick(names []string) (string, error) {
	cmd := exec.Command("fuzzel", "--dmenu", "--prompt", "context: ")
	cmd.Stdin = strings.NewReader(strings.Join(names, "\n") + "\n")
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // escape
	}
	if err != nil {
		return "", fmt.Errorf("fuzzel: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func list(cfg *config.Config, asJSON bool) error {
	if !asJSON {
		for _, x := range cfg.Contexts {
			fmt.Printf("%s\t%s\t%s\n", x.Name, x.Dir, x.Color)
		}
		return nil
	}
	type row struct {
		Name    string `json:"name"`
		Dir     string `json:"dir"`
		Color   string `json:"color"`
		Default bool   `json:"default"`
	}
	rows := make([]row, len(cfg.Contexts))
	for i, x := range cfg.Contexts {
		rows[i] = row{x.Name, x.Dir, x.Color, x.Name == cfg.Default}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}

// report prints err, and also raises a notification when stderr goes
// nowhere visible (spawned from a keybind or a desktop entry).
func report(err error) {
	fmt.Fprintf(os.Stderr, "ctx: %v\n", err)
	if st, e := os.Stderr.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 {
		return
	}
	_ = exec.Command("notify-send", "-a", "ctx", "ctx", err.Error()).Run()
}
