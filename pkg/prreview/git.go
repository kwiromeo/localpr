/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runGit runs git in root and returns stdout, stderr, and the exit error.
func runGit(ctx context.Context, root string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// repoRoot resolves the worktree root that contains dir.
func repoRoot(ctx context.Context, dir string) (string, error) {
	stdout, stderr, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("localpr: not a git worktree (%s): %w", strings.TrimSpace(stderr), err)
	}
	root := strings.TrimSpace(stdout)
	if root == "" {
		return "", fmt.Errorf("localpr: git returned an empty worktree root")
	}
	return root, nil
}

func branchExists(ctx context.Context, root, name string) bool {
	_, _, err := runGit(ctx, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// currentBranch names the checked-out branch; empty on a detached HEAD.
func currentBranch(ctx context.Context, root string) string {
	stdout, _, err := runGit(ctx, root, "branch", "--show-current")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func branchSHA(ctx context.Context, root, name string) (string, error) {
	stdout, stderr, err := runGit(ctx, root, "rev-parse", "--verify", name+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("localpr: cannot resolve branch %q: %s", name, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}

func mergeBase(ctx context.Context, root, base, head string) (string, error) {
	stdout, stderr, err := runGit(ctx, root, "merge-base", base, head)
	if err != nil {
		return "", fmt.Errorf(
			"localpr: no merge base for %s and %s: %s",
			base, head, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}

func listBranches(ctx context.Context, root string) []string {
	stdout, _, err := runGit(ctx, root, "branch", "--format=%(refname:short)")
	if err != nil {
		return nil
	}
	var branches []string
	for line := range strings.SplitSeq(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			branches = append(branches, line)
		}
	}
	return branches
}

type gitCommit struct {
	SHA          string `json:"sha"`
	Subject      string `json:"subject"`
	Author       string `json:"author"`
	RelativeDate string `json:"relativeDate"`
}

func logCommits(ctx context.Context, root, base, head string) []gitCommit {
	stdout, _, err := runGit(ctx, root, "log", base+".."+head,
		"--pretty=format:%H%x1f%s%x1f%an%x1f%ar")
	if err != nil {
		return nil
	}
	var commits []gitCommit
	for line := range strings.SplitSeq(stdout, "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\x1f", 4)
		if len(fields) != 4 {
			continue
		}
		commits = append(commits, gitCommit{
			SHA:          fields[0],
			Subject:      fields[1],
			Author:       fields[2],
			RelativeDate: fields[3],
		})
	}
	return commits
}

func shortstat(ctx context.Context, root, base, head string) string {
	stdout, _, err := runGit(ctx, root, "diff", "--shortstat", base+"..."+head)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func worktreeShortstat(ctx context.Context, root string) string {
	stdout, _, err := runGit(ctx, root, "diff", "--shortstat", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// defaultCommitMessage is the oldest commit's subject, or a merge-shaped
// message when the branches share no commits.
func defaultCommitMessage(ctx context.Context, root, base, head string) string {
	stdout, _, err := runGit(ctx, root, "log", "--reverse", "--format=%s", base+".."+head)
	if err == nil {
		for line := range strings.SplitSeq(stdout, "\n") {
			if strings.TrimSpace(line) != "" {
				return line
			}
		}
	}
	return fmt.Sprintf("Merge branch '%s' into %s", head, base)
}

// gitFileAt returns the contents of path at rev, and whether it exists.
func gitFileAt(ctx context.Context, root, rev, path string) (string, bool) {
	stdout, _, err := runGit(ctx, root, "show", rev+":"+path)
	if err != nil {
		return "", false
	}
	return stdout, true
}

// worktreeFile reads path from the working tree; ok is false when the file
// does not exist there (deleted, or never tracked).
func worktreeFile(root, path string) (string, bool) {
	p := filepath.Join(root, path)
	// A symlink reads as its target text, matching the blob view (`git show`):
	// reading through it would report a file outside the diff entirely.
	fi, err := os.Lstat(p)
	if err != nil {
		return "", false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return "", false
		}
		return target, true
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func statusPorcelain(ctx context.Context, root string) (string, error) {
	stdout, stderr, err := runGit(ctx, root, "status", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("git status failed: %s", strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}

// operationInProgress reports whether a merge, cherry-pick, revert, or rebase
// is underway in this worktree.
func operationInProgress(ctx context.Context, root string) bool {
	for _, name := range []string{
		"MERGE_HEAD",
		"CHERRY_PICK_HEAD",
		"REVERT_HEAD",
		"rebase-merge",
		"rebase-apply",
	} {
		stdout, _, err := runGit(ctx, root, "rev-parse", "--git-path", name)
		if err != nil {
			continue
		}
		p := strings.TrimSpace(stdout)
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// unmergedPaths is the list of conflicted files, collected before an abort
// clears the index.
func unmergedPaths(ctx context.Context, root string) []string {
	stdout, _, err := runGit(ctx, root, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil
	}
	var files []string
	for line := range strings.SplitSeq(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files
}

func headSHA(ctx context.Context, root string) (string, error) {
	stdout, stderr, err := runGit(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD failed: %s", strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}
