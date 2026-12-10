package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.9", true},
		{"0.1.10", "0.1.9", true},
		{"1.0.0", "1.0.0", false},
		{"0.1.0", "0.2.0", false},
		{"v0.2.0", "0.1.0", true},
		{"0.1.0", "dev", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func tarball(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	tw.Write(body)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

type server struct {
	*httptest.Server
	tag      string
	archive  []byte
	checksum string // override; default the real sum
}

func newServer(t *testing.T, tag string, binary []byte) *server {
	s := &server{tag: tag}
	asset := fmt.Sprintf("ctx_%s_linux_amd64.tar.gz", strings.TrimPrefix(tag, "v"))
	s.archive = tarball(t, "ctx", binary)
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/simonm/ctx/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"tag_name": s.tag,
			"assets": []map[string]string{
				{"name": asset, "browser_download_url": s.URL + "/dl/" + asset},
				{"name": "checksums.txt", "browser_download_url": s.URL + "/dl/checksums.txt"},
			},
		})
	})
	mux.HandleFunc("/dl/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(s.archive) })
	mux.HandleFunc("/dl/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		sum := s.checksum
		if sum == "" {
			h := sha256.Sum256(s.archive)
			sum = hex.EncodeToString(h[:])
		}
		fmt.Fprintf(w, "%s  %s\n%s  other.tar.gz\n", sum, asset, strings.Repeat("0", 64))
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func opts(s *server, exe string, current string) Options {
	return Options{API: s.URL, Repo: "simonm/ctx", Current: current, Exe: exe, OS: "linux", Arch: "amd64", Client: s.Client(), Out: &bytes.Buffer{}}
}

func writeExe(t *testing.T) string {
	exe := filepath.Join(t.TempDir(), "ctx")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestUpgradeReplacesBinary(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	exe := writeExe(t)
	updated, err := Run(opts(s, exe, "0.1.0"))
	if err != nil || !updated {
		t.Fatalf("Run = %v, %v", updated, err)
	}
	b, _ := os.ReadFile(exe)
	st, _ := os.Stat(exe)
	if string(b) != "new" || st.Mode().Perm() != 0o755 {
		t.Errorf("exe = %q %v", b, st.Mode())
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*"))
	if len(left) != 1 {
		t.Errorf("leftover files: %v", left)
	}
}

func TestUpgradeUpToDate(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	exe := writeExe(t)
	updated, err := Run(opts(s, exe, "0.2.0"))
	if err != nil || updated {
		t.Fatalf("Run = %v, %v", updated, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("exe changed: %q", b)
	}
}

func TestUpgradeCheckOnly(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	exe := writeExe(t)
	o := opts(s, exe, "0.1.0")
	o.CheckOnly = true
	updated, err := Run(o)
	if err != nil || updated {
		t.Fatalf("Run = %v, %v", updated, err)
	}
	if !strings.Contains(o.Out.(*bytes.Buffer).String(), "v0.2.0") {
		t.Errorf("out = %q", o.Out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("exe changed: %q", b)
	}
}

func TestUpgradeRejectsBadChecksum(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	s.checksum = strings.Repeat("a", 64)
	exe := writeExe(t)
	if _, err := Run(opts(s, exe, "0.1.0")); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("exe changed: %q", b)
	}
}

func TestUpgradeNoAssetForPlatform(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	o := opts(s, writeExe(t), "0.1.0")
	o.Arch = "riscv64"
	if _, err := Run(o); err == nil || !strings.Contains(err.Error(), "linux/riscv64") {
		t.Fatalf("err = %v", err)
	}
}

// A dev build comes from the working tree and may be newer than any
// release: upgrade must not replace it, though --check still reports.
func TestUpgradeLeavesDevBuildAlone(t *testing.T) {
	s := newServer(t, "v0.2.0", []byte("new"))
	exe := writeExe(t)
	if _, err := Run(opts(s, exe, "dev")); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("exe changed: %q", b)
	}
	o := opts(s, exe, "dev")
	o.CheckOnly = true
	if _, err := Run(o); err != nil {
		t.Errorf("check on dev build: %v", err)
	}
}
