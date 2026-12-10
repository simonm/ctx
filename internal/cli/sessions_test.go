package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/simonm/ctx/internal/core"
	"github.com/simonm/ctx/internal/sessions"
)

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func row(title string, last time.Time) core.Row {
	return core.Row{
		Session: sessions.Session{ID: "abc", CWD: "/h/E/proj", Title: title, Last: last,
			LastPrompt: "fix it\nplease \\o/", Branch: "dev", Prompts: 3},
		Context: "work",
	}
}

func TestAge(t *testing.T) {
	cases := map[time.Duration]string{
		30 * time.Second:    "now",
		5 * time.Minute:     "5m",
		3 * time.Hour:       "3h",
		50 * time.Hour:      "2d",
		40 * 24 * time.Hour: "Oct 31",
	}
	for d, want := range cases {
		if got := Age(now.Add(-d), now); got != want {
			t.Errorf("Age(-%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSessionLine(t *testing.T) {
	r := row("my session", now.Add(-2*time.Hour))
	f := strings.Split(SessionLine(4, r, now, "/h", false), "\t")
	if len(f) != 6 {
		t.Fatalf("fields = %q", f)
	}
	if f[0] != "4" || f[1] != " " || f[2] != "2h" || f[3] != "my session" || f[4] != "~/E/proj" {
		t.Errorf("fields = %q", f)
	}
	// The preview field is one line, printf %b-escaped.
	if strings.Contains(f[5], "\n") || !strings.Contains(f[5], `fix it\nplease \\o/`) {
		t.Errorf("preview field = %q", f[5])
	}
}

func TestSessionLineLiveAllAndUntitled(t *testing.T) {
	r := row("", now)
	r.Live = &core.Agent{PID: 9, Status: "busy"}
	f := strings.Split(SessionLine(0, r, now, "/h", true), "\t")
	if !strings.Contains(f[1], "*") || !strings.Contains(f[1], "\x1b[") {
		t.Errorf("live marker = %q", f[1])
	}
	if f[3] != "fix it please \\o/" {
		t.Errorf("untitled falls back to the last prompt: %q", f[3])
	}
	if f[4] != "@work ~/E/proj" {
		t.Errorf("all-contexts project = %q", f[4])
	}
}

func TestSessionLineStripsTabsAndTruncates(t *testing.T) {
	r := row("a\tb"+strings.Repeat("x", 100), now)
	f := strings.Split(SessionLine(0, r, now, "/h", false), "\t")
	if len(f) != 6 || len([]rune(f[3])) > 60 || !strings.HasPrefix(f[3], "a b") {
		t.Errorf("title = %q (%d fields)", f[3], len(f))
	}
}

func TestSessionPreview(t *testing.T) {
	r := row("my session", now)
	r.Live = &core.Agent{PID: 9, Status: "idle"}
	p := SessionPreview(r, "/h")
	for _, want := range []string{"my session", "abc", "~/E/proj (dev)", "work", "3 prompts", "live: pid 9, idle", "fix it\nplease"} {
		if !strings.Contains(p, want) {
			t.Errorf("preview missing %q:\n%s", want, p)
		}
	}
}
