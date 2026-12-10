package core

import (
	"strings"
	"testing"

	"github.com/simonm/ctx/internal/sessions"
)

func TestSessionsFilterByContextAndMarkLive(t *testing.T) {
	r, f := setup(t)
	f.agents = []Agent{
		{PID: 7, SessionID: "e1", Kind: "interactive", Status: "busy", Name: "live-name"},
		{PID: 8, SessionID: "gone", Kind: "interactive"},
	}
	all := []sessions.Session{
		{ID: "e1", CWD: "/h/E/proj", Title: "stored"},
		{ID: "h1", CWD: "/h/notes", Title: "home one"},
		{ID: "e2", CWD: "/h/E", Title: "work two"},
	}
	got := r.Sessions(all, "work")
	if len(got) != 2 || got[0].ID != "e1" || got[1].ID != "e2" {
		t.Fatalf("work sessions = %+v", got)
	}
	eq(t, "live", got[0].Live != nil && got[0].Live.Status == "busy", true)
	eq(t, "live title", got[0].Title, "live-name")
	eq(t, "not live", got[1].Live == nil, true)
	eq(t, "context", got[1].Context, "work")

	all2 := r.Sessions(all, "")
	eq(t, "all contexts", len(all2), 3)
	eq(t, "home ctx", all2[1].Context, "home")
}

func TestResumeFocusesLiveSessionWindow(t *testing.T) {
	r, f := setup(t)
	f.windows = []Window{{ID: "w", AppID: "kitty@home", PID: 10}}
	f.parents = map[int]int{7: 10}
	row := Row{Session: sessions.Session{ID: "e1", CWD: "/h/E/proj"}, Context: "work",
		Live: &Agent{PID: 7, SessionID: "e1", Kind: "interactive"}}
	must(t, r.Resume(row))
	eq(t, "focused", f.focused, []string{"w"})
	eq(t, "launched", len(f.launched), 0)
}

func TestResumeLiveWithoutWindowFails(t *testing.T) {
	r, f := setup(t)
	f.parents = map[int]int{7: 1}
	row := Row{Session: sessions.Session{ID: "e1"}, Context: "work",
		Live: &Agent{PID: 7, SessionID: "e1", Kind: "interactive"}}
	if err := r.Resume(row); err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("err = %v", err)
	}
}

func TestResumeAttachesBackgroundSession(t *testing.T) {
	r, f := setup(t)
	row := Row{Session: sessions.Session{ID: "b1", CWD: "/h/E/proj"}, Context: "work",
		Live: &Agent{PID: 7, SessionID: "b1", Kind: "background"}}
	must(t, r.Resume(row))
	eq(t, "argv", f.launched, [][]string{{"kitty", "--class", "kitty@work", "--directory", "/h/E/proj",
		"fish", "-c", "claude $argv; exec fish", "--", "attach", "b1"}})
}

func TestResumeLaunchesInSessionDir(t *testing.T) {
	r, f := setup(t)
	row := Row{Session: sessions.Session{ID: "e2", CWD: "/h/E/proj"}, Context: "work"}
	must(t, r.Resume(row))
	eq(t, "argv", f.launched, [][]string{{"kitty", "--class", "kitty@work", "--directory", "/h/E/proj",
		"fish", "-c", "claude $argv; exec fish", "--", "--resume", "e2"}})
	eq(t, "dir", f.dirs, []string{"/h/E/proj"})
	eq(t, "state", f.state, "work")
}

func TestResumeFallsBackToContextDir(t *testing.T) {
	r, f := setup(t)
	f.missing = map[string]bool{"/h/E/gone": true}
	row := Row{Session: sessions.Session{ID: "e3", CWD: "/h/E/gone"}, Context: "work"}
	must(t, r.Resume(row))
	eq(t, "dir", f.dirs, []string{"/h/E"})
}
