package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const transcript = `{"type":"permission-mode","sessionId":"s1"}
{"type":"user","isMeta":true,"message":{"content":"meta"},"cwd":"/w/a","timestamp":"2026-12-01T10:00:00Z","gitBranch":"dev"}
{"type":"user","message":{"content":"first prompt"},"cwd":"/w/a","timestamp":"2026-12-01T10:01:00Z","gitBranch":"dev"}
{"type":"assistant","message":{"content":[{"type":"text","text":"hi"}]},"cwd":"/w/a","timestamp":"2026-12-01T10:02:00Z"}
not json at all
{"type":"ai-title","aiTitle":"Robot title"}
{"type":"user","message":{"content":[{"type":"tool_result"}]},"cwd":"/w/a/sub","timestamp":"2026-12-01T10:03:00Z"}
{"type":"custom-title","customTitle":"old name"}
{"type":"custom-title","customTitle":"my-name"}
{"type":"user","message":{"content":"second prompt"},"cwd":"/w/a/sub","timestamp":"2026-12-01T11:00:00Z","gitBranch":"feat"}
{"type":"last-prompt","lastPrompt":"second prompt"}
{"type":"ai-title","aiTitle":"Later robot title"}
`

func TestParse(t *testing.T) {
	s := Parse(strings.NewReader(transcript))
	want := Session{
		CWD:        "/w/a",
		Title:      "my-name",
		LastPrompt: "second prompt",
		Branch:     "feat",
		Prompts:    2,
		Last:       time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
	}
	if s != want {
		t.Errorf("Parse =\n %+v\nwant\n %+v", s, want)
	}
}

func TestParseTitleFallbacks(t *testing.T) {
	ai := `{"type":"user","message":{"content":"p"},"cwd":"/x","timestamp":"2026-12-01T10:00:00Z"}
{"type":"ai-title","aiTitle":"one"}
{"type":"ai-title","aiTitle":"two"}
`
	if got := Parse(strings.NewReader(ai)).Title; got != "two" {
		t.Errorf("ai title = %q", got)
	}
	named := ai + `{"type":"agent-name","agentName":"agent"}` + "\n"
	if got := Parse(strings.NewReader(named)).Title; got != "agent" {
		t.Errorf("agent name over ai title = %q", got)
	}
	none := `{"type":"user","message":{"content":"p"},"cwd":"/x","timestamp":"2026-12-01T10:00:00Z"}`
	if got := Parse(strings.NewReader(none)).Title; got != "" {
		t.Errorf("no title = %q", got)
	}
}

func TestParseHeadless(t *testing.T) {
	in := `{"type":"user","entrypoint":"sdk-cli","message":{"content":"p"},"cwd":"/x","timestamp":"2026-12-01T10:00:00Z"}`
	if !Parse(strings.NewReader(in)).Headless {
		t.Error("sdk-cli session not headless")
	}
	if Parse(strings.NewReader(transcript)).Headless {
		t.Error("interactive session headless")
	}
}

func TestParseLongLine(t *testing.T) {
	big := `{"type":"assistant","message":{"content":"` + strings.Repeat("x", 3<<20) + `"},"timestamp":"2026-12-01T12:00:00Z"}`
	in := `{"type":"user","message":{"content":"p"},"cwd":"/x","timestamp":"2026-12-01T10:00:00Z"}` + "\n" + big + "\n" +
		`{"type":"custom-title","customTitle":"after"}` + "\n"
	s := Parse(strings.NewReader(in))
	if s.Title != "after" || s.Last.Hour() != 12 {
		t.Errorf("long line: %+v", s)
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanAndCache(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "c", "sessions.json")
	a := filepath.Join(root, "-w-a", "aaaa.jsonl")
	write(t, a, transcript)
	write(t, filepath.Join(root, "-w-b", "bbbb.jsonl"), `{"type":"permission-mode"}`+"\n") // no prompts: skipped
	write(t, filepath.Join(root, "-w-a", "aaaa", "subagents", "x.jsonl"), transcript)      // not a session

	got, err := Scan(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "aaaa" || got[0].Title != "my-name" {
		t.Fatalf("Scan = %+v", got)
	}

	// Unchanged file: served from the cache, even if the parser would now
	// see something else. Prove it by corrupting the cached title.
	c := loadCache(cache)
	e := c.Files[a]
	e.Session.Title = "cached"
	c.Files[a] = e
	saveCache(cache, c)
	got, _ = Scan(root, cache)
	if got[0].Title != "cached" {
		t.Errorf("not served from cache: %+v", got[0])
	}

	// Changed file: reparsed.
	write(t, a, transcript+`{"type":"custom-title","customTitle":"renamed"}`+"\n")
	got, _ = Scan(root, cache)
	if got[0].Title != "renamed" {
		t.Errorf("not reparsed: %+v", got[0])
	}
}

func TestScanSortsNewestFirst(t *testing.T) {
	root := t.TempDir()
	mk := func(id, ts string) {
		write(t, filepath.Join(root, "-p", id+".jsonl"),
			`{"type":"user","message":{"content":"p"},"cwd":"/p","timestamp":"`+ts+`"}`+"\n")
	}
	mk("old", "2026-01-01T00:00:00Z")
	mk("new", "2026-06-01T00:00:00Z")
	got, err := Scan(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "new" {
		t.Errorf("order: %+v", got)
	}
}
