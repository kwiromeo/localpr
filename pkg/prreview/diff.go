/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// diffArgs forces canonical `a/`…`b/` prefixes, so the page's parser and the
// viewed-state keys agree with what extractFileHashes reads. `--no-ext-diff`,
// `--no-textconv`, and `--no-color` make the output a plain patch: a textconv
// driver would number lines in converted text, which hunk expansion and
// comments cannot use.
var diffArgs = []string{
	"-c", "diff.mnemonicPrefix=false",
	"-c", "diff.noprefix=false",
	"-c", "diff.srcPrefix=a/",
	"-c", "diff.dstPrefix=b/",
	"diff", "--no-ext-diff", "--no-textconv", "--no-color",
}

// runDiff produces the patch for base...head.
func runDiff(ctx context.Context, root, base, head string) (string, error) {
	args := append(append([]string{}, diffArgs...), base+"..."+head)
	stdout, stderr, err := runGit(ctx, root, args...)
	if err != nil {
		return "", &gitError{msg: "git diff failed: " + strings.TrimSpace(stderr)}
	}
	return stdout, nil
}

// runWorktreeDiff produces the patch for the working tree against HEAD:
// staged and unstaged changes to tracked files.
func runWorktreeDiff(ctx context.Context, root string) (string, error) {
	args := append(append([]string{}, diffArgs...), "HEAD")
	stdout, stderr, err := runGit(ctx, root, args...)
	if err != nil {
		return "", &gitError{msg: "git diff failed: " + strings.TrimSpace(stderr)}
	}
	return stdout, nil
}

type gitError struct{ msg string }

func (e *gitError) Error() string { return e.msg }

// patchHash is a short content hash of the whole patch.
func patchHash(patch string) string {
	sum := sha1.Sum([]byte(patch))
	return hex.EncodeToString(sum[:])[:12]
}

// --- git path parsing (ported from core/gitPaths.ts) ---

var pathEscapes = map[byte]byte{
	'a': 7, 'b': 8, 't': 9, 'n': 10, 'v': 11, 'f': 12, 'r': 13, '"': 34, '\\': 92,
}

// unquote undoes git's C-quoting of a header path.
func unquote(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	raw := s[1 : len(s)-1]
	buf := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			buf = append(buf, raw[i])
			continue
		}
		b, skip := unescapeAt(raw, i)
		buf = append(buf, b)
		i += skip
	}
	return string(buf)
}

func unescapeAt(raw string, i int) (byte, int) {
	if i+1 >= len(raw) {
		return '\\', 0
	}
	next := raw[i+1]
	if next >= '0' && next <= '7' && i+3 < len(raw) {
		if v, err := strconv.ParseUint(raw[i+1:i+4], 8, 8); err == nil {
			return byte(v), 3
		}
	}
	if rep, ok := pathEscapes[next]; ok {
		return rep, 1
	}
	return next, 1
}

const quotedPattern = `"(?:[^"\\]|\\.)*"`

var (
	sidesRe = regexp.MustCompile(
		`^(` + quotedPattern + `|.+?) (` + quotedPattern + `|[abciow12]/.*)$`)
	prefixRe = regexp.MustCompile(`^[abciow12]/`)
	indexRe  = regexp.MustCompile(`^index [0-9a-f]+\.\.([0-9a-f]+)`)
	renameRe = regexp.MustCompile(`(?m)^rename from (.+)$`)
)

func stripSidePrefix(p string) string {
	return prefixRe.ReplaceAllString(p, "")
}

// diffGitPaths parses the old and new paths from a `diff --git` header body
// (without the leading `diff --git `) and strips side prefixes.
func diffGitPaths(rest string) (string, string) {
	runes := []rune(rest)
	half := (len(runes) - 1) / 2
	if half >= 0 && half < len(runes) && runes[half] == ' ' {
		left := stripSidePrefix(string(runes[:half]))
		right := stripSidePrefix(string(runes[half+1:]))
		if left == right {
			return left, right
		}
	}
	m := sidesRe.FindStringSubmatch(rest)
	if m == nil {
		return rest, rest
	}
	return stripSidePrefix(unquote(m[1])), stripSidePrefix(unquote(m[2]))
}

// extractFileHashes takes each file's new object id from its index line, and
// hashes the block of a file with no index line (a pure rename or a mode
// change).
func extractFileHashes(patch string) map[string]string {
	hashes := map[string]string{}
	var current string
	var block []string
	hashBlock := func() {
		if current == "" {
			return
		}
		sum := sha1.Sum([]byte(strings.Join(block, "\n")))
		hashes[current] = hex.EncodeToString(sum[:])[:12]
	}
	for line := range strings.SplitSeq(patch, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			hashBlock()
			_, to := diffGitPaths(line[len("diff --git "):])
			current = to
			block = []string{line}
			continue
		}
		if current == "" {
			continue
		}
		if strings.HasPrefix(line, "rename to ") {
			current = unquote(line[len("rename to "):])
		}
		if strings.HasPrefix(line, "index ") {
			if m := indexRe.FindStringSubmatch(line); m != nil {
				hashes[current] = m[1]
			}
			current = ""
		} else {
			block = append(block, line)
		}
	}
	hashBlock()
	return hashes
}

// diffPaths is every path in the diff, including the old names of renames.
func diffPaths(patch string, fileHashes map[string]string) map[string]bool {
	paths := map[string]bool{}
	for p := range fileHashes {
		paths[p] = true
	}
	for _, m := range renameRe.FindAllStringSubmatch(patch, -1) {
		paths[unquote(m[1])] = true
	}
	return paths
}

// --- generated files (ported from core/generated.ts) ---

var lockfiles = map[string]bool{
	"Cargo.lock":          true,
	"package-lock.json":   true,
	"npm-shrinkwrap.json": true,
	"pnpm-lock.yaml":      true,
	"yarn.lock":           true,
	"bun.lock":            true,
	"bun.lockb":           true,
	"deno.lock":           true,
	"go.sum":              true,
	"poetry.lock":         true,
	"uv.lock":             true,
	"Pipfile.lock":        true,
	"Gemfile.lock":        true,
	"composer.lock":       true,
	"flake.lock":          true,
}

func isLockfile(file string) bool {
	return lockfiles[filepath.Base(file)]
}

// generatedFiles reports the files the page starts collapsed: the
// linguist-generated attribute decides whenever git specifies it, then
// lockfile names.
func generatedFiles(ctx context.Context, root string, files []string) []string {
	if len(files) == 0 {
		return []string{}
	}
	attrs := checkAttr(ctx, root, files)
	out := make([]string, 0, len(files))
	for _, file := range files {
		value, ok := attrs[file]
		if !ok || value == "unspecified" {
			if isLockfile(file) {
				out = append(out, file)
			}
			continue
		}
		if value != "unset" && value != "false" {
			out = append(out, file)
		}
	}
	return out
}

func checkAttr(ctx context.Context, root string, files []string) map[string]string {
	var stdin strings.Builder
	for _, f := range files {
		stdin.WriteString(f)
		stdin.WriteByte(0)
	}
	cmd := exec.CommandContext(ctx, "git", "check-attr", "-z", "--stdin", "linguist-generated")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(stdin.String())
	out, err := cmd.Output()
	if err != nil {
		return map[string]string{}
	}
	fields := strings.Split(string(out), "\x00")
	values := map[string]string{}
	for i := 0; i+2 < len(fields); i += 3 {
		values[fields[i]] = fields[i+2]
	}
	return values
}
