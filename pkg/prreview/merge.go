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
	if sess.worktree {
		writeError(w, http.StatusConflict, "worktree_review", "an uncommitted review cannot be merged")
		return
	}
	if !requireBranches(w, sess) {
		return
	}
	strategy, message, ok := s.validateMerge(w, sess, req)
	if !ok {
		return
	}
	s.finishMerge(w, r, sess, strategy, message, req.DeleteHead)
}

func (s *server) validateMerge(
	w http.ResponseWriter,
	sess session,
	req mergeRequest,
) (Strategy, string, bool) {
	if req.Base != sess.base || req.Head != sess.head {
		writeError(w, http.StatusConflict, "stale_branches",
			"the review's branches changed; reload before merging")
		return "", "", false
	}
	strategy, ok := validStrategy(req.Strategy)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_strategy",
			"strategy must be merge, squash, or rebase")
		return "", "", false
	}
	message := strings.TrimSpace(req.CommitMessage)
	if strategy != StrategyRebase && message == "" {
		message = defaultCommitMessage(s.ctx, s.root, sess.base, sess.head)
	}
	if dirty, err := statusPorcelain(s.ctx, s.root); err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return "", "", false
	} else if dirty != "" {
		writeError(w, http.StatusBadRequest, "dirty_worktree",
			"the worktree has uncommitted changes")
		return "", "", false
	}
	if operationInProgress(s.ctx, s.root) {
		writeError(w, http.StatusBadRequest, "operation_in_progress",
			"a merge, rebase, cherry-pick, or revert is already in progress")
		return "", "", false
	}
	if len(logCommits(s.ctx, s.root, sess.base, sess.head)) == 0 {
		writeError(w, http.StatusBadRequest, "no_commits", "no commits between base and head")
		return "", "", false
	}
	return strategy, message, true
}

func (s *server) finishMerge(
	w http.ResponseWriter,
	r *http.Request,
	sess session,
	strategy Strategy,
	message string,
	deleteHead bool,
) {
	files, failure := s.runMerge(sess, strategy, message)
	if failure != nil {
		writeMergeFailure(w, files, failure)
		return
	}
	sha, err := headSHA(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	if deleteHead {
		s.deleteHeadBranch(sess.head, strategy)
	}
	if err := s.recordMerge(r.Context(), sess.id, strategy, sha); err != nil {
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

func writeMergeFailure(w http.ResponseWriter, files []string, failure *mergeFailure) {
	if failure.cleanupErr != nil {
		writeError(w, http.StatusInternalServerError, "cleanup_failed", failure.cleanupErr.Error())
		return
	}
	if len(files) > 0 {
		writeConflict(w, files)
		return
	}
	writeError(w, http.StatusInternalServerError, "git_failed", failure.gitErr.Error())
}

func (s *server) deleteHeadBranch(head string, strategy Strategy) {
	flag := "-d"
	if strategy != StrategyMerge {
		flag = "-D"
	}
	if _, stderr, err := runGit(s.ctx, s.root, "branch", flag, head); err != nil {
		fmt.Fprintf(os.Stderr, "localpr: cannot delete branch %s: %s\n",
			head, strings.TrimSpace(stderr))
	}
}

func (s *server) recordMerge(
	ctx context.Context,
	id string,
	strategy Strategy,
	sha string,
) error {
	if err := setSessionStatus(ctx, s.db, id, StatusMerged, string(strategy), sha); err != nil {
		return err
	}
	return setSetting(ctx, s.db, "last_strategy", string(strategy))
}

type mergeFailure struct {
	gitErr     error
	cleanupErr error
}

// runMerge performs the strategy's git commands and rolls back a conflict.
// It returns the unmerged files when the failure was a conflict.
func (s *server) runMerge(
	sess session,
	strategy Strategy,
	message string,
) ([]string, *mergeFailure) {
	switch strategy {
	case StrategyMerge:
		return s.mergeBranch(sess, message)
	case StrategySquash:
		return s.squashBranch(sess, message)
	case StrategyRebase:
		return s.rebaseBranch(sess)
	}
	return nil, &mergeFailure{gitErr: fmt.Errorf("unknown strategy %q", strategy)}
}

func (s *server) mergeBranch(sess session, message string) ([]string, *mergeFailure) {
	if failure := s.checkoutBranch(sess.base); failure != nil {
		return nil, failure
	}
	_, stderr, err := runGit(s.ctx, s.root, "merge", "--no-ff", sess.head, "-m", message)
	if err == nil {
		return nil, nil
	}
	files := unmergedPaths(s.ctx, s.root)
	_, abortStderr, abortErr := runGit(s.ctx, s.root, "merge", "--abort")
	if abortErr != nil {
		if dirty, _ := statusPorcelain(s.ctx, s.root); dirty != "" {
			_, resetStderr, resetErr := runGit(s.ctx, s.root, "reset", "--hard", "HEAD")
			if resetErr != nil {
				return nil, &mergeFailure{cleanupErr: fmt.Errorf(
					"git merge --abort failed: %s; git reset --hard failed: %s",
					strings.TrimSpace(abortStderr), strings.TrimSpace(resetStderr))}
			}
		}
	}
	return files, &mergeFailure{gitErr: fmt.Errorf(
		"git merge failed: %s", strings.TrimSpace(stderr))}
}

func (s *server) squashBranch(sess session, message string) ([]string, *mergeFailure) {
	if failure := s.checkoutBranch(sess.base); failure != nil {
		return nil, failure
	}
	_, stderr, err := runGit(s.ctx, s.root, "merge", "--squash", sess.head)
	if err != nil {
		files := unmergedPaths(s.ctx, s.root)
		_, resetStderr, resetErr := runGit(s.ctx, s.root, "reset", "--hard", "HEAD")
		if resetErr != nil {
			return nil, &mergeFailure{cleanupErr: fmt.Errorf(
				"git reset --hard failed: %s", strings.TrimSpace(resetStderr))}
		}
		s.removeSquashMessage()
		return files, &mergeFailure{gitErr: fmt.Errorf(
			"git merge --squash failed: %s", strings.TrimSpace(stderr))}
	}
	if _, stderr, err := runGit(s.ctx, s.root, "commit", "-m", message); err != nil {
		return nil, &mergeFailure{gitErr: fmt.Errorf(
			"git commit failed: %s", strings.TrimSpace(stderr))}
	}
	return nil, nil
}

func (s *server) rebaseBranch(sess session) ([]string, *mergeFailure) {
	if failure := s.checkoutBranch(sess.head); failure != nil {
		return nil, failure
	}
	_, stderr, err := runGit(s.ctx, s.root, "rebase", sess.base)
	if err != nil {
		files := unmergedPaths(s.ctx, s.root)
		_, abortStderr, abortErr := runGit(s.ctx, s.root, "rebase", "--abort")
		if abortErr != nil {
			return nil, &mergeFailure{cleanupErr: fmt.Errorf(
				"git rebase --abort failed: %s", strings.TrimSpace(abortStderr))}
		}
		if failure := cleanupFailure(s.checkoutBranch(sess.base)); failure != nil {
			return nil, failure
		}
		return files, &mergeFailure{gitErr: fmt.Errorf(
			"git rebase failed: %s", strings.TrimSpace(stderr))}
	}
	if failure := s.checkoutBranch(sess.base); failure != nil {
		return nil, failure
	}
	_, ffStderr, ffErr := runGit(s.ctx, s.root, "merge", "--ff-only", sess.head)
	if ffErr != nil {
		return nil, &mergeFailure{gitErr: fmt.Errorf(
			"git merge --ff-only failed: %s", strings.TrimSpace(ffStderr))}
	}
	return nil, nil
}

func (s *server) checkoutBranch(branch string) *mergeFailure {
	_, stderr, err := runGit(s.ctx, s.root, "checkout", branch)
	if err != nil {
		return &mergeFailure{gitErr: fmt.Errorf(
			"git checkout %s failed: %s", branch, strings.TrimSpace(stderr))}
	}
	return nil
}

func cleanupFailure(failure *mergeFailure) *mergeFailure {
	if failure == nil {
		return nil
	}
	return &mergeFailure{cleanupErr: failure.gitErr}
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
