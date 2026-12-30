/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

package web

import (
	"bytes"
	"io/fs"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

var moduleScript = regexp.MustCompile(`<script[^>]*type="module"[^>]*src="([^"]+)"`)

// TestEmbeddedPageServesTheApp fails when the embedded page is a placeholder
// or when index.html and the assets it references come from different builds.
func TestEmbeddedPageServesTheApp(t *testing.T) {
	body, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	if !bytes.Contains(body, []byte(`id="root"`)) {
		t.Fatal("embedded index.html has no #root mount point")
	}

	m := moduleScript.FindSubmatch(body)
	if m == nil {
		t.Fatal("embedded index.html has no module script")
	}
	name := strings.TrimPrefix(string(m[1]), "./")
	if _, err := fs.Stat(FS(), name); err != nil {
		t.Fatalf("index.html references %s, which is not in the embedded page: %v", name, err)
	}
}

// TestBuiltPageIsTracked fails when the page a release needs is not in the
// repository, since go install compiles from tagged source and cannot build it.
func TestBuiltPageIsTracked(t *testing.T) {
	root, ok := repoRoot(t)
	if !ok {
		t.Skip("not a git checkout")
	}

	embedded := embeddedFiles(t)

	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--", "internal/web/dist").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	tracked := make(map[string]bool, len(embedded))
	for p := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		tracked[strings.TrimPrefix(p, "internal/web/dist/")] = true
	}

	for _, name := range embedded {
		if !tracked[name] {
			t.Errorf("embedded file %s is not tracked by git; commit internal/web/dist", name)
			break
		}
	}
	if len(tracked) != len(embedded) {
		t.Errorf(
			"git tracks %d files under internal/web/dist, the embedded page has %d",
			len(tracked), len(embedded),
		)
	}
}

func embeddedFiles(t *testing.T) []string {
	t.Helper()
	var names []string
	err := fs.WalkDir(FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded page: %v", err)
	}
	return names
}

func repoRoot(t *testing.T) (string, bool) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		return "", false
	}
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}
