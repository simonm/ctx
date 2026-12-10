// Package upgrade replaces the running binary with the latest GitHub
// release, after checking it against the release's checksums.txt.
package upgrade

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Options says where to look and what to replace.
type Options struct {
	API       string // https://api.github.com
	Repo      string // owner/name
	Current   string // running version; "dev" counts as older than any release
	Exe       string // path of the binary to replace
	OS, Arch  string
	CheckOnly bool
	Client    *http.Client
	Out       io.Writer
}

type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// Run upgrades when a newer release exists. It reports whether the binary
// was replaced.
func Run(o Options) (bool, error) {
	var rel release
	if err := getJSON(o.Client, o.API+"/repos/"+o.Repo+"/releases/latest", &rel); err != nil {
		return false, fmt.Errorf("latest release: %w", err)
	}
	if !Newer(rel.Tag, o.Current) {
		fmt.Fprintf(o.Out, "ctx %s is up to date (latest %s)\n", o.Current, rel.Tag)
		return false, nil
	}
	fmt.Fprintf(o.Out, "ctx %s -> %s\n", o.Current, rel.Tag)
	if o.CheckOnly {
		return false, nil
	}
	if o.Current == "dev" {
		// Built from a working tree (make install): it may be ahead of every
		// release, so replacing it could quietly take features away.
		return false, fmt.Errorf("this is a development build; reinstall a release by hand to switch")
	}

	name := fmt.Sprintf("ctx_%s_%s_%s.tar.gz", strings.TrimPrefix(rel.Tag, "v"), o.OS, o.Arch)
	var assetURL, sumsURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case name:
			assetURL = a.URL
		case "checksums.txt":
			sumsURL = a.URL
		}
	}
	if assetURL == "" {
		return false, fmt.Errorf("release %s has no build for %s/%s", rel.Tag, o.OS, o.Arch)
	}
	if sumsURL == "" {
		return false, fmt.Errorf("release %s has no checksums.txt", rel.Tag)
	}

	archive, err := get(o.Client, assetURL)
	if err != nil {
		return false, fmt.Errorf("download %s: %w", name, err)
	}
	sums, err := get(o.Client, sumsURL)
	if err != nil {
		return false, fmt.Errorf("download checksums.txt: %w", err)
	}
	if err := verify(archive, sums, name); err != nil {
		return false, err
	}
	bin, err := extract(archive, "ctx")
	if err != nil {
		return false, err
	}
	if err := replace(o.Exe, bin); err != nil {
		return false, err
	}
	fmt.Fprintf(o.Out, "installed %s at %s\n", rel.Tag, o.Exe)
	return true, nil
}

// Newer reports whether version a is newer than b (major.minor.patch, an
// optional leading v; anything unparsable counts as 0).
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) [3]int {
	var out [3]int
	for i, p := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3) {
		if j := strings.IndexAny(p, "-+"); j >= 0 {
			p = p[:j]
		}
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

func get(c *http.Client, url string) ([]byte, error) {
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func getJSON(c *http.Client, url string, v any) error {
	b, err := get(c, url)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// verify checks archive against the sha256sum-format line for name.
func verify(archive, sums []byte, name string) error {
	sum := sha256.Sum256(archive)
	got := hex.EncodeToString(sum[:])
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if f[0] != got {
				return fmt.Errorf("checksum mismatch for %s", name)
			}
			return nil
		}
	}
	return fmt.Errorf("checksum for %s not listed", name)
}

func extract(archive []byte, want string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s not in archive", want)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == want {
			return io.ReadAll(io.LimitReader(tr, 64<<20))
		}
	}
}

// replace writes bin beside exe and renames it over exe, so the swap is
// atomic and the running process keeps its old inode.
func replace(exe string, bin []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".ctx-upgrade-*")
	if err != nil {
		return fmt.Errorf("cannot write beside %s: %w", exe, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), exe)
}
