package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/simonm/ctx/internal/core"
)

// Age is a short "how long ago": now, 5m, 3h, 2d, then a date.
func Age(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return t.In(now.Location()).Format("Jan 2")
}

const (
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	reset  = "\x1b[0m"
)

// SessionLine renders one fzf row, tab-separated: index, live marker, age,
// title, project dir, and a printf-%b-escaped preview. fzf shows fields
// 2..5 and previews with `printf '%b' {6}`.
func SessionLine(i int, r core.Row, now time.Time, home string, all bool) string {
	mark := " "
	if r.Live != nil {
		colour := green
		if r.Live.Status == "busy" {
			colour = yellow
		}
		mark = colour + "*" + reset
	}
	title := r.Title
	if title == "" {
		title = r.LastPrompt
	}
	if title == "" {
		title = "(untitled)"
	}
	proj := tilde(r.CWD, home)
	if all {
		proj = "@" + r.Context + " " + proj
	}
	return strings.Join([]string{
		fmt.Sprint(i), mark, Age(r.Last, now), truncate(oneLine(title), 60), oneLine(proj),
		escape(SessionPreview(r, home)),
	}, "\t")
}

// SessionPreview is the text fzf shows beside the list.
func SessionPreview(r core.Row, home string) string {
	var b strings.Builder
	title := r.Title
	if title == "" {
		title = "(untitled)"
	}
	fmt.Fprintf(&b, "%s\n%s\n\n", title, r.ID)
	dir := tilde(r.CWD, home)
	if r.Branch != "" && r.Branch != "HEAD" {
		dir += " (" + r.Branch + ")"
	}
	fmt.Fprintf(&b, "%s\n@%s, %d prompts, last %s\n", dir, r.Context, r.Prompts,
		r.Last.Local().Format("2006-01-02 15:04"))
	if r.Live != nil {
		fmt.Fprintf(&b, "live: pid %d, %s\n", r.Live.PID, r.Live.Status)
	} else {
		b.WriteString("not running: enter resumes it\n")
	}
	if r.LastPrompt != "" {
		fmt.Fprintf(&b, "\nLast prompt:\n%s\n", r.LastPrompt)
	}
	return b.String()
}

func tilde(p, home string) string {
	if p == home {
		return "~"
	}
	if rel, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + rel
	}
	return p
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}

// escape makes s one tab-free line that printf %b turns back into s.
func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", " ").Replace(s)
}
