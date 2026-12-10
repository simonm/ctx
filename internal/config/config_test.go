package config

import (
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const home = "/home/u"

const sample = `
default = "home"

[app.term]
id = "kitty"
exec = ["kitty", "--class", "{app_id}", "--directory", "{dir}"]

[app.firefox]
exec = ["firefox", "-P", "{firefox_profile}", "--name", "{app_id}"]
new_window = ["--new-window"]

[app.claude]
id = "kitty"
find = "claude"
exec = ["kitty", "--class", "{app_id}", "fish", "-c", "claude $argv; exec fish"]

[app.nautilus]
app_id = "org.gnome.Nautilus"
exec = ["nautilus", "--new-window", "{dir}"]

[[context]]
name = "home"
dir = "~"
color = "#a6e3a1"
firefox_profile = "Home-Profile"

[[context]]
name = "work"
dir = "~/Projects/Work"
color = "#89b4fa"
firefox_profile = "Work-Profile"

[[context]]
name = "work-sub"
dir = "~/Projects/Work/deep"
color = "#000000"
firefox_profile = "x"
`

func mustParse(t *testing.T, s string) *Config {
	t.Helper()
	c, err := Parse([]byte(s), home)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func parseErr(t *testing.T, s, want string) {
	t.Helper()
	_, err := Parse([]byte(s), home)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Parse error = %v, want containing %q", err, want)
	}
}

func TestContextsKeepFileOrderAndExpandTilde(t *testing.T) {
	c := mustParse(t, sample)
	var names, dirs []string
	for _, x := range c.Contexts {
		names = append(names, x.Name)
		dirs = append(dirs, x.Dir)
	}
	if !reflect.DeepEqual(names, []string{"home", "work", "work-sub"}) {
		t.Errorf("names = %v", names)
	}
	if !reflect.DeepEqual(dirs, []string{home, home + "/Projects/Work", home + "/Projects/Work/deep"}) {
		t.Errorf("dirs = %v", dirs)
	}
	if c.Contexts[1].Color != "#89b4fa" || c.Contexts[1].Vars["firefox_profile"] != "Work-Profile" {
		t.Errorf("work = %+v", c.Contexts[1])
	}
}

func TestVarsExpandTilde(t *testing.T) {
	c := mustParse(t, strings.Replace(sample, `firefox_profile = "Home-Profile"`, `firefox_profile = "~/p"`, 1))
	if got := c.Contexts[0].Vars["firefox_profile"]; got != home+"/p" {
		t.Errorf("var = %q", got)
	}
	if got := c.Contexts[1].Vars["firefox_profile"]; got != "Work-Profile" {
		t.Errorf("plain var = %q", got)
	}
}

func TestWhichLongestPrefix(t *testing.T) {
	c := mustParse(t, sample)
	cases := map[string]string{
		home:                             "home",
		home + "/Notes":                  "home",
		home + "/Projects/Work":          "work",
		home + "/Projects/Work/x/y":      "work",
		home + "/Projects/Work/deep/z":   "work-sub",
		home + "/Projects/WorkX":         "home",
		home + "/Projects/Work/../Other": "home",
		"/tmp":                           "home", // outside every dir: default
		home + "/Projects/Work/deep/../": "work",
	}
	for in, want := range cases {
		if got := c.Which(in); got != want {
			t.Errorf("Which(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWindowID(t *testing.T) {
	c := mustParse(t, sample)
	work, _ := c.Context("work")
	for app, want := range map[string]string{
		"term":     "kitty@work",
		"firefox":  "firefox@work",
		"nautilus": "org.gnome.Nautilus",
	} {
		if got := c.WindowID(c.Apps[app], work); got != want {
			t.Errorf("WindowID(%s) = %q, want %q", app, got, want)
		}
	}
}

func TestCommand(t *testing.T) {
	c := mustParse(t, sample)
	work, _ := c.Context("work")
	ff := c.Apps["firefox"]
	base := []string{"firefox", "-P", "Work-Profile", "--name", "firefox@work"}

	if got := c.Command(ff, work, false, nil); !reflect.DeepEqual(got, base) {
		t.Errorf("open: %v", got)
	}
	if got, want := c.Command(ff, work, true, nil), append(append([]string{}, base...), "--new-window"); !reflect.DeepEqual(got, want) {
		t.Errorf("new: %v", got)
	}
	// Extra args replace new_window: a URL opens in a tab of the profile.
	if got, want := c.Command(ff, work, true, []string{"https://x"}), append(append([]string{}, base...), "https://x"); !reflect.DeepEqual(got, want) {
		t.Errorf("new+url: %v", got)
	}
	term := c.Command(c.Apps["term"], work, false, nil)
	if want := []string{"kitty", "--class", "kitty@work", "--directory", home + "/Projects/Work"}; !reflect.DeepEqual(term, want) {
		t.Errorf("term: %v", term)
	}
	// Placeholders inside a string are left alone unless they are {name}.
	cl := c.Command(c.Apps["claude"], work, false, []string{"--resume", "abc"})
	if cl[len(cl)-3] != "claude $argv; exec fish" || cl[len(cl)-1] != "abc" {
		t.Errorf("claude: %v", cl)
	}
}

func TestAppFlags(t *testing.T) {
	c := mustParse(t, sample)
	if c.Apps["claude"].Find != "claude" || c.Apps["term"].Find != "" {
		t.Errorf("find: %+v", c.Apps)
	}
	if c.Apps["term"].Name != "term" {
		t.Errorf("name: %+v", c.Apps["term"])
	}
}

func TestValidation(t *testing.T) {
	ctx := "\n[[context]]\nname = \"home\"\ndir = \"~\"\ncolor = \"#ffffff\"\n"
	app := "\n[app.term]\nexec = [\"kitty\"]\n"

	parseErr(t, `default = "nope"`+app+ctx, `default context "nope"`)
	parseErr(t, app, "no contexts")
	parseErr(t, ctx, "no apps")
	parseErr(t, app+ctx+ctx, `duplicate context "home"`)
	parseErr(t, app+"\n[[context]]\nname = \"a@b\"\ndir = \"~\"\ncolor = \"#ffffff\"\n", `invalid context name "a@b"`)
	parseErr(t, app+"\n[[context]]\nname = \"x\"\ncolor = \"#ffffff\"\n", `context "x": no dir`)
	parseErr(t, app+"\n[[context]]\nname = \"x\"\ndir = \"~\"\n", `context "x": no color`)
	parseErr(t, app+"\n[[context]]\nname = \"x\"\ndir = \"~\"\ncolor = \"green\"\n", `context "x": color "green" is not #rrggbb`)
	parseErr(t, "\n[app.term]\n"+ctx, `app "term": no exec`)
	parseErr(t, "\n[app.term]\nexec = [\"x\"]\nfind = \"bogus\"\n"+ctx, `app "term": unknown find "bogus"`)
	parseErr(t, "\n[app.term]\nexec = [\"x\"]\ntypo = 1\n"+ctx, `unknown key app.term.typo`)
	parseErr(t, "\n[app.term]\nexec = [\"x\", \"{profile}\"]\n"+ctx, `app "term" in context "home": unknown placeholder {profile}`)
	parseErr(t, app+"\n[[context]]\nname = \"x\"\ndir = \"~\"\ncolor = \"#ffffff\"\nn = 3\n", "context")
	parseErr(t, app+"\n[[context]]\nname = \"x\"\ndir = \"~\"\ncolor = \"#ffffff\"\napp_id = \"y\"\n", `context "x": app_id is reserved`)
}

func TestDefaultIsFirstContextWhenUnset(t *testing.T) {
	c := mustParse(t, strings.Replace(sample, `default = "home"`, "", 1))
	if c.Default != "home" {
		t.Errorf("Default = %q", c.Default)
	}
}

func TestExampleFileParses(t *testing.T) {
	c, err := Load("../../contexts.example.toml", home)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Contexts) == 0 || len(c.Apps) == 0 {
		t.Errorf("example: %d contexts, %d apps", len(c.Contexts), len(c.Apps))
	}
}

// The example's claude app wraps claude in `fish -c`. fish takes any
// dash-prefixed word before `--` as its own option, so `--resume <id>`
// must arrive in $argv intact. Runs fish for real: argv comparisons
// missed this once.
func TestExampleClaudePassesDashArgsThroughFish(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish not installed")
	}
	c, err := Load("../../contexts.example.toml", home)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := c.Context("home")
	argv := c.Command(c.Apps["claude"], x, false, []string{"--resume", "abc"})
	i := slices.Index(argv, "fish")
	if i < 0 || i+2 >= len(argv) || argv[i+1] != "-c" {
		t.Fatalf("no fish -c in %q", argv)
	}
	rest := slices.Clone(argv[i+3:])
	cmd := exec.Command(fish, append([]string{"--no-config", "-c", `printf '%s\n' $argv`}, rest...)...)
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "--resume\nabc\n" {
		t.Errorf("fish -c ... %q: %v, output %q", rest, err, out)
	}
}
