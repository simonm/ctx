// Package config loads the ctx contexts file: the contexts (name, directory,
// colour, free-form variables) and the apps that can be raised or launched in
// each of them.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Find strategies an app can use instead of matching windows by app_id.
const FindClaude = "claude"

// Context is one named working context.
type Context struct {
	Name  string
	Dir   string // absolute, ~ expanded
	Color string
	Vars  map[string]string // every other key, usable as {key} in exec
}

// App is something ctx can raise or launch.
type App struct {
	Name      string   `toml:"-"`
	ID        string   `toml:"id"`         // app_id prefix; default the app name
	AppID     string   `toml:"app_id"`     // fixed app_id shared by all contexts
	Exec      []string `toml:"exec"`       // argv template
	NewWindow []string `toml:"new_window"` // appended by `new` when no args are given
	Find      string   `toml:"find"`       // "" (by app_id) or "claude"
}

// Config is the parsed contexts file.
type Config struct {
	Default  string
	Contexts []Context
	Apps     map[string]App
}

type file struct {
	Default string              `toml:"default"`
	App     map[string]App      `toml:"app"`
	Context []map[string]string `toml:"context"`
}

var (
	nameRE        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	colorRE       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	placeholderRE = regexp.MustCompile(`\{([a-z_][a-z0-9_]*)\}`)
)

// DefaultPath is $XDG_CONFIG_HOME/ctx/contexts.toml.
func DefaultPath(home string) string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "ctx", "contexts.toml")
}

// Load reads and parses the file at path.
func Load(path, home string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data, home)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse parses a contexts file. home expands a leading ~ in dirs.
func Parse(data []byte, home string) (*Config, error) {
	var f file
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return nil, err
	}
	if u := md.Undecoded(); len(u) > 0 {
		keys := make([]string, len(u))
		for i, k := range u {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("unknown key %s", strings.Join(keys, ", "))
	}

	c := &Config{Default: f.Default, Apps: map[string]App{}}
	if len(f.Context) == 0 {
		return nil, errors.New("no contexts")
	}
	if len(f.App) == 0 {
		return nil, errors.New("no apps")
	}

	seen := map[string]bool{}
	for _, m := range f.Context {
		x := Context{Name: m["name"], Dir: m["dir"], Color: m["color"], Vars: map[string]string{}}
		if !nameRE.MatchString(x.Name) {
			return nil, fmt.Errorf("invalid context name %q", x.Name)
		}
		if seen[x.Name] {
			return nil, fmt.Errorf("duplicate context %q", x.Name)
		}
		seen[x.Name] = true
		if x.Dir == "" {
			return nil, fmt.Errorf("context %q: no dir", x.Name)
		}
		if x.Color == "" {
			return nil, fmt.Errorf("context %q: no color", x.Name)
		}
		if !colorRE.MatchString(x.Color) {
			return nil, fmt.Errorf("context %q: color %q is not #rrggbb", x.Name, x.Color)
		}
		x.Dir = expandHome(x.Dir, home)
		for k, v := range m {
			switch k {
			case "name", "dir", "color":
			case "app_id":
				return nil, fmt.Errorf("context %q: %s is reserved", x.Name, k)
			default:
				if v == "~" || strings.HasPrefix(v, "~/") {
					v = expandHome(v, home)
				}
				x.Vars[k] = v
			}
		}
		c.Contexts = append(c.Contexts, x)
	}

	if c.Default == "" {
		c.Default = c.Contexts[0].Name
	} else if !seen[c.Default] {
		return nil, fmt.Errorf("default context %q is not defined", c.Default)
	}

	names := make([]string, 0, len(f.App))
	for n := range f.App {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		a := f.App[n]
		a.Name = n
		if a.ID == "" {
			a.ID = n
		}
		if len(a.Exec) == 0 {
			return nil, fmt.Errorf("app %q: no exec", n)
		}
		if a.Find != "" && a.Find != FindClaude {
			return nil, fmt.Errorf("app %q: unknown find %q", n, a.Find)
		}
		for _, x := range c.Contexts {
			if _, err := c.expand(a, x, a.Exec); err != nil {
				return nil, fmt.Errorf("app %q in context %q: %w", n, x.Name, err)
			}
		}
		c.Apps[n] = a
	}
	return c, nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return filepath.Clean(p)
}

// Context returns the context with this name.
func (c *Config) Context(name string) (Context, bool) {
	for _, x := range c.Contexts {
		if x.Name == name {
			return x, true
		}
	}
	return Context{}, false
}

// Names returns the context names in file order.
func (c *Config) Names() []string {
	n := make([]string, len(c.Contexts))
	for i, x := range c.Contexts {
		n[i] = x.Name
	}
	return n
}

// Which returns the context whose dir is the longest prefix of path (an
// absolute path), else the default context.
func (c *Config) Which(path string) string {
	path = filepath.Clean(path)
	best, bestLen := c.Default, -1
	for _, x := range c.Contexts {
		d := x.Dir
		if (path == d || strings.HasPrefix(path, d+"/") || d == "/") && len(d) > bestLen {
			best, bestLen = x.Name, len(d)
		}
	}
	return best
}

// WindowID is the app_id windows of app get in context x.
func (c *Config) WindowID(a App, x Context) string {
	if a.AppID != "" {
		return a.AppID
	}
	return a.ID + "@" + x.Name
}

// Command builds the argv that launches app a in context x. newWindow adds
// the app's new_window args, unless args (e.g. a URL) are given.
func (c *Config) Command(a App, x Context, newWindow bool, args []string) []string {
	argv, err := c.expand(a, x, a.Exec)
	if err != nil {
		// Parse checked every app against every context.
		panic(err)
	}
	if newWindow && len(args) == 0 {
		argv = append(argv, a.NewWindow...)
	}
	return append(argv, args...)
}

func (c *Config) expand(a App, x Context, tmpl []string) ([]string, error) {
	vars := map[string]string{"app_id": c.WindowID(a, x), "dir": x.Dir, "name": x.Name}
	for k, v := range x.Vars {
		vars[k] = v
	}
	out := make([]string, len(tmpl))
	var missing error
	for i, s := range tmpl {
		out[i] = placeholderRE.ReplaceAllStringFunc(s, func(m string) string {
			k := m[1 : len(m)-1]
			v, ok := vars[k]
			if !ok && missing == nil {
				missing = fmt.Errorf("unknown placeholder %s", m)
			}
			return v
		})
	}
	return out, missing
}
