package core

import (
	"errors"
	"reflect"
	"testing"

	"github.com/simonm/ctx/internal/config"
)

const cfgText = `
[app.term]
id = "kitty"
exec = ["kitty", "--class", "{app_id}", "--directory", "{dir}"]

[app.firefox]
exec = ["firefox", "-P", "{profile}", "--name", "{app_id}"]
new_window = ["--new-window"]

[app.claude]
id = "kitty"
find = "claude"
exec = ["kitty", "--class", "{app_id}", "--directory", "{dir}", "fish", "-c", "claude $argv; exec fish", "--"]

[app.nautilus]
app_id = "org.gnome.Nautilus"
exec = ["nautilus", "--new-window", "{dir}"]

[[context]]
name = "home"
dir = "~"
color = "#111111"
profile = "H"

[[context]]
name = "work"
dir = "~/E"
color = "#222222"
profile = "E"
`

type fake struct {
	windows  []Window
	agents   []Agent
	parents  map[int]int
	missing  map[string]bool // dirs that do not exist
	state    string
	focused  []string
	launched [][]string
	dirs     []string
}

func (f *fake) Windows() ([]Window, error) { return f.windows, nil }
func (f *fake) Focus(id string) error      { f.focused = append(f.focused, id); return nil }
func (f *fake) Agents() ([]Agent, error)   { return f.agents, nil }
func (f *fake) Parent(pid int) (int, error) {
	if p, ok := f.parents[pid]; ok {
		return p, nil
	}
	return 0, errors.New("no such pid")
}
func (f *fake) Launch(argv []string, dir string) error {
	f.launched = append(f.launched, argv)
	f.dirs = append(f.dirs, dir)
	return nil
}
func (f *fake) DirExists(d string) bool { return !f.missing[d] }
func (f *fake) LoadState() string       { return f.state }
func (f *fake) SaveState(c string) error {
	f.state = c
	return nil
}

func setup(t *testing.T) (*Runner, *fake) {
	t.Helper()
	cfg, err := config.Parse([]byte(cfgText), "/h")
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	return &Runner{Cfg: cfg, Home: "/h", WM: f, Claude: f, Procs: f, Exec: f, FS: f, State: f}, f
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestCurrentFromActiveWindow(t *testing.T) {
	r, f := setup(t)
	f.state = "home"
	f.windows = []Window{{ID: "a", AppID: "kitty@home"}, {ID: "b", AppID: "firefox@work", Active: true}}
	eq(t, "current", r.Current(), "work")
}

func TestCurrentFallsBackToStateThenDefault(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "a", AppID: "Slack", Active: true}, {ID: "b", AppID: "x@nope"}}
	eq(t, "no state", r.Current(), "home")
	f.state = "work"
	eq(t, "state", r.Current(), "work")
	f.state = "gone"
	eq(t, "stale state", r.Current(), "home")
	f.windows = []Window{{ID: "a", AppID: "x@nope", Active: true}}
	eq(t, "unknown suffix", r.Current(), "home")
}

func TestOpenRaisesAndCycles(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{
		{ID: "1", AppID: "kitty@work"},
		{ID: "2", AppID: "kitty@home", Active: true},
		{ID: "3", AppID: "kitty@work"},
	}
	must(t, r.Open("term", "work", false, nil))
	eq(t, "first", f.focused, []string{"1"})
	f.windows[1].Active, f.windows[0].Active = false, true
	must(t, r.Open("term", "work", false, nil))
	f.windows[0].Active, f.windows[2].Active = false, true
	must(t, r.Open("term", "work", false, nil))
	eq(t, "cycle", f.focused, []string{"1", "3", "1"})
	eq(t, "launched", len(f.launched), 0)
	eq(t, "state", f.state, "work")
}

func TestOpenLaunchesWhenNoWindow(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "1", AppID: "kitty@home", Active: true}}
	must(t, r.Open("term", "work", false, nil))
	eq(t, "argv", f.launched, [][]string{{"kitty", "--class", "kitty@work", "--directory", "/h/E"}})
	eq(t, "dir", f.dirs, []string{"/h/E"})
}

func TestOpenEmptyContextMeansCurrent(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "1", AppID: "firefox@work", Active: true}}
	must(t, r.Open("term", "", false, nil))
	eq(t, "argv", f.launched[0][2], "kitty@work")
}

func TestOpenWithArgsAlwaysLaunches(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "1", AppID: "firefox@home"}}
	must(t, r.Open("firefox", "home", false, []string{"https://x"}))
	eq(t, "focused", len(f.focused), 0)
	eq(t, "argv", f.launched, [][]string{{"firefox", "-P", "H", "--name", "firefox@home", "https://x"}})
}

func TestNewAlwaysLaunchesWithNewWindow(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "1", AppID: "firefox@home"}}
	must(t, r.Open("firefox", "home", true, nil))
	eq(t, "focused", len(f.focused), 0)
	eq(t, "argv", f.launched, [][]string{{"firefox", "-P", "H", "--name", "firefox@home", "--new-window"}})
}

func TestMissingDirFallsBackToHome(t *testing.T) {
	r, f := setup(t)
	f.missing = map[string]bool{"/h/E": true}
	must(t, r.Open("term", "work", true, nil))
	eq(t, "argv", f.launched, [][]string{{"kitty", "--class", "kitty@work", "--directory", "/h"}})
}

func TestSharedAppRaisesByFixedID(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "n", AppID: "org.gnome.Nautilus"}}
	must(t, r.Open("nautilus", "work", false, nil))
	eq(t, "focused", f.focused, []string{"n"})
}

func TestClaudeRaisesLiveSessionWindowInContext(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{
		{ID: "wh", AppID: "kitty@home", PID: 10},
		{ID: "we", AppID: "kitty@home", PID: 20, Active: true}, // app_id is irrelevant for claude
	}
	f.agents = []Agent{
		{PID: 101, CWD: "/h/notes", Kind: "interactive"},
		{PID: 201, CWD: "/h/E/proj", Kind: "interactive"},
		{PID: 301, CWD: "/h/E/bg", Kind: "background"},
	}
	f.parents = map[int]int{101: 100, 100: 10, 201: 200, 200: 20, 301: 20}
	must(t, r.Open("claude", "work", false, nil))
	eq(t, "focused", f.focused, []string{"we"})
	eq(t, "launched", len(f.launched), 0)
}

func TestClaudeLaunchesWhenNoSession(t *testing.T) {
	r, f := setup(t)
	f.agents = []Agent{{PID: 101, CWD: "/h/notes", Kind: "interactive"}}
	f.parents = map[int]int{101: 1}
	must(t, r.Open("claude", "work", false, nil))
	eq(t, "argv", f.launched, [][]string{{"kitty", "--class", "kitty@work", "--directory", "/h/E", "fish", "-c", "claude $argv; exec fish", "--"}})
}

func TestUnknownAppAndContext(t *testing.T) {
	r, _ := setup(t)
	if err := r.Open("nope", "home", false, nil); err == nil {
		t.Error("unknown app: no error")
	}
	if err := r.Open("term", "nope", false, nil); err == nil {
		t.Error("unknown context: no error")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// umbriel marks one focused window per workspace; only one is active.
func TestCurrentAndCycleUseActiveWindow(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{
		{ID: "1", AppID: "kitty@home", Focused: true},
		{ID: "2", AppID: "kitty@work", Focused: true},
		{ID: "3", AppID: "kitty@work", Focused: true, Active: true},
	}
	eq(t, "current", r.Current(), "work")
	must(t, r.Open("term", "work", false, nil))
	eq(t, "cycled from active", f.focused, []string{"2"})
}

func TestSetCurrentRecordsLastUsed(t *testing.T) {
	r, f := setup(t)
	must(t, r.SetCurrent("work"))
	eq(t, "state", f.state, "work")
	eq(t, "current falls back to it", r.Current(), "work")
	if err := r.SetCurrent("nope"); err == nil {
		t.Error("unknown context: no error")
	}
	eq(t, "state kept", f.state, "work")
}
