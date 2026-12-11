/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// mergeLocks serializes the operations that move branches in one worktree.
var mergeLocks sync.Map // map[string]*sync.Mutex

func mergeLockFor(root string) *sync.Mutex {
	value, _ := mergeLocks.LoadOrStore(root, &sync.Mutex{})
	return value.(*sync.Mutex)
}

func (s *server) handleMerge(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	var req mergeRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	lock := mergeLockFor(s.root)
	lock.Lock()
	defer lock.Unlock()

	sess := s.sessionCopy()
	if sess.status != "open" {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	if req.Base != sess.base || req.Head != sess.head {
		writeError(w, http.StatusConflict, "stale_branches",
			"the review's branches changed; reload before merging")
		return
	}
	strategy, ok := validStrategy(req.Strategy)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_strategy", "strategy must be merge, squash, or rebase")
		return
	}
	message := strings.TrimSpace(req.CommitMessage)
	if strategy != StrategyRebase && message == "" {
		message = defaultCommitMessage(s.ctx, s.root, sess.base, sess.head)
	}
	if dirty, err := statusPorcelain(s.ctx, s.root); err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	} else if dirty != "" {
		writeError(w, http.StatusBadRequest, "dirty_worktree", "the worktree has uncommitted changes")
		return
	}
	if operationInProgress(s.ctx, s.root) {
		writeError(w, http.StatusBadRequest, "operation_in_progress",
			"a merge, rebase, cherry-pick, or revert is already in progress")
		return
	}
	if len(logCommits(s.ctx, s.root, sess.base, sess.head)) == 0 {
		writeError(w, http.StatusBadRequest, "no_commits", "no commits between base and head")
		return
	}

	files, failure := s.runMerge(sess, strategy, message)
	if failure != nil {
		if failure.cleanupErr != nil {
			writeError(w, http.StatusInternalServerError, "cleanup_failed", failure.cleanupErr.Error())
			return
		}
		if len(files) > 0 {
			writeConflict(w, files)
			return
		}
		writeError(w, http.StatusInternalServerError, "git_failed", failure.gitErr.Error())
		return
	}

	sha, err := headSHA(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	if req.DeleteHead {
		flag := "-d"
		if strategy != StrategyMerge {
			flag = "-D"
		}
		if _, stderr, err := runGit(s.ctx, s.root, "branch", flag, sess.head); err != nil {
			fmt.Fprintf(os.Stderr, "localpr: cannot delete branch %s: %s\n", sess.head, strings.TrimSpace(stderr))
		}
	}
	if err := setSessionStatus(r.Context(), s.db, sess.id, StatusMerged, string(strategy), sha); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	if err := setSetting(r.Context(), s.db, "last_strategy", string(strategy)); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.sess.status = StatusMerged
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, mergeResponse{
		Ok: true, Status: StatusMerged, Strategy: strategy, MergeSHA: sha,
	})
	s.resolve(ReviewResult{Status: StatusMerged, Strategy: strategy, MergeSHA: sha})
}

type mergeFailure struct {
	gitErr     error
	cleanupErr error
}

// runMerge performs the strategy's git commands and rolls back a conflict.
// It returns the unmerged files when the failure was a conflict.
func (s *server) runMerge(sess session, strategy Strategy, message string) ([]string, *mergeFailure) {
	switch strategy {
	case StrategyMerge:
		_, stderr, err := runGit(s.ctx, s.root, "checkout", sess.base)
		if err != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf("git checkout %s failed: %s", sess.base, strings.TrimSpace(stderr))}
		}
		_, stderr, err = runGit(s.ctx, s.root, "merge", "--no-ff", sess.head, "-m", message)
		if err == nil {
			return nil, nil
		}
		files := unmergedPaths(s.ctx, s.root)
		_, abortStderr, abortErr := runGit(s.ctx, s.root, "merge", "--abort")
		if abortErr != nil {
			if dirty, _ := statusPorcelain(s.ctx, s.root); dirty != "" {
				if _, resetStderr, resetErr := runGit(s.ctx, s.root, "reset", "--hard", "HEAD"); resetErr != nil {
					return nil, &mergeFailure{cleanupErr: fmt.Errorf(
						"git merge --abort failed: %s; git reset --hard failed: %s",
						strings.TrimSpace(abortStderr), strings.TrimSpace(resetStderr))}
				}
			}
		}
		return files, &mergeFailure{gitErr: fmt.Errorf("git merge failed: %s", strings.TrimSpace(stderr))}

	case StrategySquash:
		_, stderr, err := runGit(s.ctx, s.root, "checkout", sess.base)
		if err != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf("git checkout %s failed: %s", sess.base, strings.TrimSpace(stderr))}
		}
		_, stderr, err = runGit(s.ctx, s.root, "merge", "--squash", sess.head)
		if err != nil {
			files := unmergedPaths(s.ctx, s.root)
			if _, resetStderr, resetErr := runGit(s.ctx, s.root, "reset", "--hard", "HEAD"); resetErr != nil {
				return nil, &mergeFailure{cleanupErr: fmt.Errorf(
					"git reset --hard failed: %s", strings.TrimSpace(resetStderr))}
			}
			s.removeSquashMessage()
			return files, &mergeFailure{gitErr: fmt.Errorf("git merge --squash failed: %s", strings.TrimSpace(stderr))}
		}
		if _, stderr, err := runGit(s.ctx, s.root, "commit", "-m", message); err != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf("git commit failed: %s", strings.TrimSpace(stderr))}
		}
		return nil, nil

	case StrategyRebase:
		_, stderr, err := runGit(s.ctx, s.root, "checkout", sess.head)
		if err != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf("git checkout %s failed: %s", sess.head, strings.TrimSpace(stderr))}
		}
		_, stderr, err = runGit(s.ctx, s.root, "rebase", sess.base)
		if err != nil {
			files := unmergedPaths(s.ctx, s.root)
			_, abortStderr, abortErr := runGit(s.ctx, s.root, "rebase", "--abort")
			if abortErr != nil {
				return nil, &mergeFailure{cleanupErr: fmt.Errorf(
					"git rebase --abort failed: %s", strings.TrimSpace(abortStderr))}
			}
			if _, checkoutStderr, checkoutErr := runGit(s.ctx, s.root, "checkout", sess.base); checkoutErr != nil {
				return nil, &mergeFailure{cleanupErr: fmt.Errorf(
					"git checkout %s failed: %s", sess.base, strings.TrimSpace(checkoutStderr))}
			}
			return files, &mergeFailure{gitErr: fmt.Errorf("git rebase failed: %s", strings.TrimSpace(stderr))}
		}
		if _, checkoutStderr, checkoutErr := runGit(s.ctx, s.root, "checkout", sess.base); checkoutErr != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf(
				"git checkout %s failed: %s", sess.base, strings.TrimSpace(checkoutStderr))}
		}
		if _, ffStderr, ffErr := runGit(s.ctx, s.root, "merge", "--ff-only", sess.head); ffErr != nil {
			return nil, &mergeFailure{gitErr: fmt.Errorf(
				"git merge --ff-only failed: %s", strings.TrimSpace(ffStderr))}
		}
		return nil, nil
	}
	return nil, &mergeFailure{gitErr: fmt.Errorf("unknown strategy %q", strategy)}
}

// removeSquashMessage deletes the leftover squash commit message, if any.
func (s *server) removeSquashMessage() {
	stdout, _, err := runGit(s.ctx, s.root, "rev-parse", "--git-path", "SQUASH_MSG")
	if err != nil {
		return
	}
	p := strings.TrimSpace(stdout)
	if p == "" {
		return
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(s.root, p)
	}
	_ = os.Remove(p)
}
