// Package sessions reads Claude Code's session transcripts
// (~/.claude/projects/<project>/<session-id>.jsonl) into one-line summaries.
//
// The transcript format is internal to Claude Code, so this reads only a
// handful of fields, skips lines it cannot parse, and scans whole files:
// titles can be renamed anywhere in a session, and the newest one wins.
package sessions

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Session summarises one transcript.
type Session struct {
	ID         string    `json:"id"`
	CWD        string    `json:"cwd"` // where it started: resume runs here
	Title      string    `json:"title"`
	LastPrompt string    `json:"last_prompt"`
	Branch     string    `json:"branch"`
	Prompts    int       `json:"prompts"` // typed prompts, not tool results
	Last       time.Time `json:"last"`
	Headless   bool      `json:"headless"` // claude -p / SDK: not worth picking
}

type record struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	CWD         string `json:"cwd"`
	Timestamp   string `json:"timestamp"`
	GitBranch   string `json:"gitBranch"`
	Entrypoint  string `json:"entrypoint"`
	CustomTitle string `json:"customTitle"`
	AITitle     string `json:"aiTitle"`
	AgentName   string `json:"agentName"`
	LastPrompt  string `json:"lastPrompt"`
	Message     *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// Parse summarises a transcript. ID is left for the caller.
func Parse(r io.Reader) Session {
	var s Session
	var t titles
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var rec record
			if json.Unmarshal(line, &rec) == nil {
				apply(&s, &t, rec)
			}
		}
		if err != nil {
			break
		}
	}
	s.Title = cmp.Or(t.custom, t.agent, t.ai)
	return s
}

// titles keeps the newest of each kind; a rename beats a --name beats
// Claude's own summary.
type titles struct{ custom, agent, ai string }

func apply(s *Session, t *titles, rec record) {
	switch rec.Type {
	case "custom-title":
		t.custom = rec.CustomTitle
	case "agent-name":
		t.agent = rec.AgentName
	case "ai-title":
		t.ai = rec.AITitle
	case "last-prompt":
		s.LastPrompt = rec.LastPrompt
	case "user", "assistant":
		if s.CWD == "" && rec.CWD != "" {
			s.CWD = rec.CWD
		}
		if rec.Entrypoint == "sdk-cli" {
			s.Headless = true
		}
		if rec.GitBranch != "" {
			s.Branch = rec.GitBranch
		}
		if t, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil && t.After(s.Last) {
			s.Last = t
		}
		if rec.Type == "user" && !rec.IsMeta && rec.Message != nil &&
			len(rec.Message.Content) > 0 && rec.Message.Content[0] == '"' {
			s.Prompts++
		}
	}
}

// cacheVersion changes whenever Session or Parse changes meaning.
const cacheVersion = 3

type entry struct {
	Size    int64   `json:"size"`
	ModTime int64   `json:"mtime"`
	Session Session `json:"session"`
}

type cache struct {
	Version int              `json:"version"`
	Files   map[string]entry `json:"files"`
}

func loadCache(path string) cache {
	c := cache{Version: cacheVersion, Files: map[string]entry{}}
	if path == "" {
		return c
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var got cache
	if json.Unmarshal(b, &got) != nil || got.Version != cacheVersion || got.Files == nil {
		return c
	}
	return got
}

func saveCache(path string, c cache) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sessions-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Scan summarises every session under root (the projects dir), newest
// first, reparsing only files whose size or mtime changed since cachePath
// was written. Sessions with no typed prompt, and headless ones, are dropped. cachePath ""
// disables the cache.
func Scan(root, cachePath string) ([]Session, error) {
	paths, err := filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	old := loadCache(cachePath)
	next := cache{Version: cacheVersion, Files: make(map[string]entry, len(paths))}

	var todo []string
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		e, ok := old.Files[p]
		if ok && e.Size == st.Size() && e.ModTime == st.ModTime().UnixNano() {
			next.Files[p] = e
			continue
		}
		next.Files[p] = entry{Size: st.Size(), ModTime: st.ModTime().UnixNano()}
		todo = append(todo, p)
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	work := make(chan string)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for p := range work {
				s, err := parseFile(p)
				mu.Lock()
				if err != nil {
					delete(next.Files, p)
				} else {
					e := next.Files[p]
					e.Session = s
					next.Files[p] = e
				}
				mu.Unlock()
			}
		})
	}
	for _, p := range todo {
		work <- p
	}
	close(work)
	wg.Wait()

	if len(todo) > 0 || len(old.Files) != len(next.Files) {
		_ = saveCache(cachePath, next) // a cold cache next time is fine
	}

	var out []Session
	for _, e := range next.Files {
		if e.Session.Prompts > 0 && !e.Session.Headless {
			out = append(out, e.Session)
		}
	}
	slices.SortFunc(out, func(a, b Session) int {
		if c := b.Last.Compare(a.Last); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func parseFile(path string) (Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return Session{}, err
	}
	defer f.Close()
	s := Parse(f)
	s.ID = strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if s.ID == "" {
		return s, errors.New("no id")
	}
	return s, nil
}

// DefaultRoot is Claude Code's projects dir, honouring CLAUDE_CONFIG_DIR.
func DefaultRoot(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "projects")
	}
	return filepath.Join(home, ".claude", "projects")
}

// DefaultCache is $XDG_CACHE_HOME/ctx/sessions.json.
func DefaultCache(home string) string {
	d := os.Getenv("XDG_CACHE_HOME")
	if d == "" {
		d = filepath.Join(home, ".cache")
	}
	return filepath.Join(d, "ctx", "sessions.json")
}
