/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitCmd runs git in dir and fails the test on error.
func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// newRepo makes a temp repo on main with a local identity.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q", "-b", "main")
	gitCmd(t, dir, "config", "user.email", "a@b")
	gitCmd(t, dir, "config", "user.name", "a")
	return dir
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "-m", message)
}

func shortHash(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])[:12]
}

func TestExtractFileHashes(t *testing.T) {
	patch := `diff --git a/a.ts b/a.ts
index 1111111..2222222 100644
--- a/a.ts
+++ b/a.ts
@@ -1 +1 @@
-one
+two
diff --git a/old/name.ts b/new/name.ts
similarity index 100%
rename from old/name.ts
rename to new/name.ts
diff --git "a/space name.ts" "b/space name.ts"
index 3333333..4444444 100644
--- "a/space name.ts"
+++ "b/space name.ts"
@@ -1 +1 @@
-a
+b
diff --git a/mode.sh b/mode.sh
old mode 100644
new mode 100755`

	renamedBlock := strings.Join([]string{
		"diff --git a/old/name.ts b/new/name.ts",
		"similarity index 100%",
		"rename from old/name.ts",
		"rename to new/name.ts",
	}, "\n")
	modeBlock := strings.Join([]string{
		"diff --git a/mode.sh b/mode.sh",
		"old mode 100644",
		"new mode 100755",
	}, "\n")

	want := map[string]string{
		"a.ts":          "2222222",
		"new/name.ts":   shortHash(renamedBlock),
		"space name.ts": "4444444",
		"mode.sh":       shortHash(modeBlock),
	}
	got := extractFileHashes(patch)
	if len(got) != len(want) {
		t.Fatalf("hashes = %v, want %v", got, want)
	}
	for file, hash := range want {
		if got[file] != hash {
			t.Errorf("%s = %q, want %q", file, got[file], hash)
		}
	}
	paths := diffPaths(patch, got)
	if !paths["old/name.ts"] {
		t.Errorf("diffPaths = %v, want the old name of the rename", paths)
	}
}

func TestGeneratedFiles(t *testing.T) {
	repo := newRepo(t)
	writeFile(t, repo, "go.sum", "x\n")
	writeFile(t, repo, "gen.ts", "x\n")
	writeFile(t, repo, ".gitattributes", "gen.ts linguist-generated=true\n")
	writeFile(t, repo, "plain.ts", "x\n")
	commitAll(t, repo, "init")

	got := generatedFiles(t.Context(), repo, []string{"go.sum", "gen.ts", "plain.ts"})
	want := map[string]bool{"go.sum": true, "gen.ts": true}
	if len(got) != len(want) {
		t.Fatalf("generated = %v, want go.sum and gen.ts", got)
	}
	for _, file := range got {
		if !want[file] {
			t.Errorf("unexpected generated file %q", file)
		}
	}
}
