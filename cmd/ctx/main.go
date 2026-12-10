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
	"strconv"
	"strings"
	"time"

	"github.com/simonm/ctx/internal/cli"
	"github.com/simonm/ctx/internal/config"
	"github.com/simonm/ctx/internal/core"
	"github.com/simonm/ctx/internal/sessions"
	"github.com/simonm/ctx/internal/sys"
	"github.com/simonm/ctx/internal/upgrade"
	"golang.org/x/term"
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
			report(err, false)
			os.Exit(1)
		}
		return
	}
	if err := run(c); err != nil {
		report(err, c.Popup)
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
		if c.Context != "" {
			return r.SetCurrent(c.Context)
		}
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
		return pickSession(r, c, home)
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
// nowhere visible: spawned from a keybind or a desktop entry, or in the
// picker window, which closes as soon as ctx exits.
func report(err error, notify bool) {
	fmt.Fprintf(os.Stderr, "ctx: %v\n", err)
	if !notify && isTerminal(os.Stderr) {
		return
	}
	_ = exec.Command("notify-send", "-a", "ctx", "ctx", err.Error()).Run()
}

// isTerminal asks the tty driver, not the file mode: /dev/null, which is
// what a keybind's stdin usually is, is a character device too.
func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

// pickSession runs the session picker. Without a terminal (a keybind) it
// reopens itself in a floating kitty, after fixing the context: once the
// picker window has focus, "current" would no longer mean anything.
func pickSession(r *core.Runner, c cli.Cmd, home string) error {
	scope := "--all"
	ctxName := ""
	if !c.All {
		x, err := r.Resolve(c.Context)
		if err != nil {
			return err
		}
		ctxName, scope = x.Name, "@"+x.Name
	}
	if !c.Popup && !isTerminal(os.Stdin) {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return r.Exec.Launch([]string{"kitty", "--class", cli.PickerAppID, "--title", "ctx sessions",
			exe, "sessions", "--popup", scope}, home)
	}

	all, err := sessions.Scan(sessions.DefaultRoot(home), sessions.DefaultCache(home))
	if err != nil {
		return err
	}
	rows := r.Sessions(all, ctxName)
	if len(rows) == 0 {
		return fmt.Errorf("no Claude sessions in %s", strings.TrimPrefix(scope, "--"))
	}
	var in strings.Builder
	now := time.Now()
	for i, row := range rows {
		in.WriteString(cli.SessionLine(i, row, now, home, c.All))
		in.WriteByte('\n')
	}
	cmd := exec.Command("fzf", "--ansi", "--no-sort", "--layout", "reverse",
		"--delimiter", "\t", "--with-nth", "2..5", "--nth", "3..4",
		"--prompt", "sessions "+strings.TrimPrefix(scope, "--")+"> ",
		"--header", "enter: focus if live, else resume   * live (yellow: busy)",
		"--with-shell", "sh -c", "--preview", "printf '%b' {6}",
		"--preview-window", "down,40%,wrap")
	cmd.Stdin = strings.NewReader(in.String())
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && (ee.ExitCode() == 1 || ee.ExitCode() == 130) {
		return nil // no match, or escape
	}
	if err != nil {
		return fmt.Errorf("fzf: %w", err)
	}
	idx, _, _ := strings.Cut(string(out), "\t")
	i, err := strconv.Atoi(idx)
	if err != nil || i < 0 || i >= len(rows) {
		return fmt.Errorf("fzf returned %q", out)
	}
	return r.Resume(rows[i])
}
