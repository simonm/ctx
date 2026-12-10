package sys

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCleanEnvDropsClaudeVars(t *testing.T) {
	in := []string{"PATH=/bin", "CLAUDE_CODE_CHILD_SESSION=1", "CLAUDECODE=1", "HOME=/h", "XCLAUDE=keep"}
	want := []string{"PATH=/bin", "HOME=/h", "XCLAUDE=keep"}
	if got := CleanEnv(in); !reflect.DeepEqual(got, want) {
		t.Errorf("CleanEnv = %v", got)
	}
}

func TestParseStatPPID(t *testing.T) {
	cases := map[string]int{
		"123 (bash) S 45 123 123 0":   45,
		"123 (my (odd) name) R 7 1 1": 7,
		"123 (a) b) c) S 99 0":        99,
	}
	for in, want := range cases {
		got, err := parseStatPPID(in)
		if err != nil || got != want {
			t.Errorf("parseStatPPID(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := parseStatPPID("garbage"); err == nil {
		t.Error("garbage: no error")
	}
}

func TestParentOfSelf(t *testing.T) {
	p, err := Procs{}.Parent(os.Getpid())
	if err != nil || p != os.Getppid() {
		t.Errorf("Parent(self) = %d, %v; want %d", p, err, os.Getppid())
	}
}

func TestStateRoundTrip(t *testing.T) {
	s := StateFile{Path: filepath.Join(t.TempDir(), "a", "current")}
	if got := s.LoadState(); got != "" {
		t.Errorf("empty = %q", got)
	}
	if err := s.SaveState("work"); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadState(); got != "work" {
		t.Errorf("after save = %q", got)
	}
}
