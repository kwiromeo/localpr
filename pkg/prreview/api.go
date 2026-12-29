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
	"database/sql"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type okResponse struct {
	Ok bool `json:"ok"`
}

type diffResponse struct {
	Patch      string            `json:"patch"`
	Revset     string            `json:"revset"`
	Repo       string            `json:"repo"`
	Cwd        string            `json:"cwd"`
	FileHashes map[string]string `json:"fileHashes"`
	PatchHash  string            `json:"patchHash"`
	TabSize    int               `json:"tabSize"`
	Viewed     map[string]string `json:"viewed"`
	Generated  []string          `json:"generated"`
	Comments   []StoredComment   `json:"comments"`
}

type commentsResponse struct {
	Comments []StoredComment `json:"comments"`
}

// Review modes the page reads to pick its header.
const (
	modeBranches = "branches"
	modeWorktree = "worktree"
)

type prMetaResponse struct {
	Mode                 string      `json:"mode"`
	BaseBranch           string      `json:"baseBranch"`
	HeadBranch           string      `json:"headBranch"`
	CurrentBranch        string      `json:"currentBranch"`
	Branches             []string    `json:"branches"`
	Commits              []gitCommit `json:"commits"`
	Shortstat            string      `json:"shortstat"`
	DefaultCommitMessage string      `json:"defaultCommitMessage"`
	LastStrategy         Strategy    `json:"lastStrategy"`
	AheadCount           int         `json:"aheadCount"`
}

type commentRequest struct {
	File      string `json:"file"`
	Side      string `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	LineText  string `json:"lineText"`
	Quote     string `json:"quote"`
	Body      string `json:"body"`
}

type retargetRequest struct {
	BaseBranch string `json:"baseBranch"`
	HeadBranch string `json:"headBranch"`
}

type mergeRequest struct {
	Base          string `json:"base"`
	Head          string `json:"head"`
	Strategy      string `json:"strategy"`
	CommitMessage string `json:"commitMessage"`
	DeleteHead    bool   `json:"deleteHead"`
}

type mergeResponse struct {
	Ok       bool     `json:"ok"`
	Status   string   `json:"status"`
	Strategy Strategy `json:"strategy"`
	MergeSHA string   `json:"mergeSha"`
}

func sortedPaths(patch string, fileHashes map[string]string) []string {
	paths := diffPaths(patch, fileHashes)
	out := make([]string, 0, len(paths))
	for p := range paths {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (s *server) handleDiff(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionCopy()
	if !requireBranches(w, sess) {
		return
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	fileHashes := extractFileHashes(patch)
	files := sortedPaths(patch, fileHashes)
	viewed, err := loadViewed(r.Context(), s.db, sess.id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	stored, err := listComments(r.Context(), s.db, sess.id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	hash := patchHash(patch)
	s.mu.Lock()
	s.sess.patchHash = hash
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, diffResponse{
		Patch:      patch,
		Revset:     sess.revset(),
		Repo:       filepath.Base(s.root),
		Cwd:        s.root,
		FileHashes: fileHashes,
		PatchHash:  hash,
		TabSize:    2,
		Viewed:     viewed,
		Generated:  generatedFiles(s.ctx, s.root, files),
		Comments:   reanchorAll(s.ctx, s.root, sess, stored, files),
	})
}

func (s *server) handleDiffHash(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionCopy()
	if !requireBranches(w, sess) {
		return
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"hash": patchHash(patch)})
}

type fileContentsResponse struct {
	OldContents *string `json:"oldContents"`
	NewContents *string `json:"newContents"`
}

func (s *server) handleFileContents(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionCopy()
	if !requireBranches(w, sess) {
		return
	}
	file := r.URL.Query().Get("path")
	oldPath := r.URL.Query().Get("oldPath")
	if oldPath == "" {
		oldPath = file
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	paths := diffPaths(patch, extractFileHashes(patch))
	if file == "" || !paths[file] {
		writeError(w, http.StatusBadRequest, "not_in_diff", "not a file in this diff: "+file)
		return
	}
	if !paths[oldPath] {
		writeError(w, http.StatusBadRequest, "not_in_diff", "not a file in this diff: "+oldPath)
		return
	}
	resp := fileContentsResponse{}
	if content, ok := sess.contentAt(s.ctx, s.root, sess.mergeBase, oldPath, false); ok {
		resp.OldContents = &content
	}
	if content, ok := sess.contentAt(s.ctx, s.root, sess.headSHA, file, true); ok {
		resp.NewContents = &content
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleListComments(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionCopy()
	if !requireBranches(w, sess) {
		return
	}
	stored, err := listComments(r.Context(), s.db, sess.id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	files := sortedPaths(patch, extractFileHashes(patch))
	writeJSON(w, http.StatusOK, commentsResponse{
		Comments: reanchorAll(s.ctx, s.root, sess, stored, files),
	})
}

func (s *server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	var req commentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	sess := s.sessionCopy()
	if sess.status != "open" {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	if !requireBranches(w, sess) {
		return
	}
	if msg := invalidCommentReason(req); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	stored, ok := s.newCommentAnchor(w, sess, req, patch)
	if !ok {
		return
	}
	id, err := insertComment(r.Context(), s.db, sess.id, stored)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, StoredComment{
		ID:        id,
		File:      stored.File,
		Side:      stored.Side,
		Line:      stored.AnchorStart,
		EndLine:   stored.AnchorEnd,
		Quote:     stored.Quote,
		Body:      stored.Body,
		Stale:     false,
		CreatedAt: nowStamp(),
	})
}

// newCommentAnchor checks that a new comment lands on a file in this diff and
// captures its anchor. On failure it writes the error response and reports
// false.
func (s *server) newCommentAnchor(
	w http.ResponseWriter, sess session, req commentRequest, patch string,
) (storedComment, bool) {
	if !diffPaths(patch, extractFileHashes(patch))[req.File] {
		writeError(w, http.StatusBadRequest, "not_in_diff", "not a file in this diff: "+req.File)
		return storedComment{}, false
	}
	stored, err := captureAnchor(s.ctx, s.root, sess, req.File, req.Side,
		req.StartLine, req.EndLine, req.LineText, req.Quote, req.Body)
	if err == errStaleDiff {
		writeError(w, http.StatusConflict, "stale_diff", "the diff changed; reload before commenting")
		return storedComment{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return storedComment{}, false
	}
	return stored, true
}

func invalidCommentReason(req commentRequest) string {
	switch {
	case req.Side != "additions" && req.Side != "deletions":
		return "side must be additions or deletions"
	case req.StartLine < 1 || req.EndLine < req.StartLine:
		return "line range is invalid"
	case strings.TrimSpace(req.Body) == "":
		return "comment body is empty"
	}
	return ""
}

func (s *server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such comment")
		return
	}
	sess := s.sessionCopy()
	ok, err := deleteComment(r.Context(), s.db, sess.id, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such comment")
		return
	}
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

func (s *server) handlePrMeta(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionCopy()
	commits := []gitCommit{}
	stats, message := "", ""
	mode := modeBranches
	switch {
	case sess.worktree:
		mode = modeWorktree
		stats = worktreeShortstat(s.ctx, s.root)
	case sess.branchesSelected():
		commits = logCommits(s.ctx, s.root, sess.base, sess.head)
		if commits == nil {
			commits = []gitCommit{}
		}
		stats = shortstat(s.ctx, s.root, sess.base, sess.head)
		message = defaultCommitMessage(s.ctx, s.root, sess.base, sess.head)
	}
	branches := listBranches(s.ctx, s.root)
	if branches == nil {
		branches = []string{}
	}
	writeJSON(w, http.StatusOK, prMetaResponse{
		Mode:                 mode,
		BaseBranch:           sess.base,
		HeadBranch:           sess.head,
		CurrentBranch:        currentBranch(s.ctx, s.root),
		Branches:             branches,
		Commits:              commits,
		Shortstat:            stats,
		DefaultCommitMessage: message,
		LastStrategy:         lastStrategy(r.Context(), s.db),
		AheadCount:           len(commits),
	})
}

func (s *server) handleRetarget(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	var req retargetRequest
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
		writeError(w, http.StatusConflict, "worktree_review", "this review covers uncommitted changes")
		return
	}
	base, head, code, msg := s.retargetBranches(sess, req)
	if code != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return
	}
	state, ok := s.retargetState(w, base, head)
	if !ok {
		return
	}
	next := sess
	next.base, next.head = base, head
	next.baseSHA, next.headSHA = state.baseSHA, state.headSHA
	next.mergeBase, next.patchHash = state.mergeBase, patchHash(state.patch)
	if err := persistRetarget(r.Context(), s.db, next); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.sess = next
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

// handleWorktreeReview switches this run to reviewing the working tree
// against HEAD. It is the chooser's uncommitted entry.
func (s *server) handleWorktreeReview(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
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
	next, err := worktreeSession(s.ctx, s.root, sess)
	if err != nil {
		writeError(w, http.StatusBadRequest, "git_failed", err.Error())
		return
	}
	if err := persistRetarget(r.Context(), s.db, next); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.sess = next
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

func (s *server) retargetBranches(
	sess session,
	req retargetRequest,
) (string, string, string, string) {
	base, head := sess.base, sess.head
	if req.BaseBranch != "" {
		base = req.BaseBranch
	}
	if req.HeadBranch != "" {
		head = req.HeadBranch
	}
	if !branchExists(s.ctx, s.root, base) || !branchExists(s.ctx, s.root, head) {
		return "", "", "invalid_branch", "both branches must exist locally"
	}
	if base == head {
		return "", "", "same_branch", "base and head must differ"
	}
	return base, head, "", ""
}

// retargetSnapshot is the diff state a retarget switches the review to.
type retargetSnapshot struct {
	baseSHA, headSHA, mergeBase, patch string
}

// retargetState resolves both branches and the diff between them. On failure it
// writes the error response and reports false.
func (s *server) retargetState(
	w http.ResponseWriter, base, head string,
) (retargetSnapshot, bool) {
	baseSHA, err := branchSHA(s.ctx, s.root, base)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_branch", err.Error())
		return retargetSnapshot{}, false
	}
	headSHA, err := branchSHA(s.ctx, s.root, head)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_branch", err.Error())
		return retargetSnapshot{}, false
	}
	mb, err := mergeBase(s.ctx, s.root, base, head)
	if err != nil {
		writeError(w, http.StatusBadRequest, "git_failed", err.Error())
		return retargetSnapshot{}, false
	}
	patch, err := runDiff(s.ctx, s.root, base, head)
	if err != nil {
		writeError(w, http.StatusBadRequest, "git_failed", err.Error())
		return retargetSnapshot{}, false
	}
	return retargetSnapshot{
		baseSHA:   baseSHA,
		headSHA:   headSHA,
		mergeBase: mb,
		patch:     patch,
	}, true
}

func persistRetarget(ctx context.Context, db *sql.DB, next session) error {
	if err := updateSessionBranches(ctx, db, next); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM viewed WHERE session_id = ?`, next.id)
	return err
}

func (s *server) handleSend(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	sess := s.sessionCopy()
	if sess.status != "open" {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	if !requireBranches(w, sess) {
		return
	}
	patch, err := sess.patch(s.ctx, s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_failed", err.Error())
		return
	}
	files := sortedPaths(patch, extractFileHashes(patch))
	stored, err := listComments(r.Context(), s.db, sess.id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	comments := reanchorAll(s.ctx, s.root, sess, stored, files)
	if len(comments) == 0 {
		writeError(w, http.StatusBadRequest, "no_comments", "add a comment before requesting changes")
		return
	}
	if err := setSessionStatus(
		r.Context(), s.db, sess.id, StatusChangesRequested, "", "",
	); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.sess.status = StatusChangesRequested
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		Ok       bool            `json:"ok"`
		Status   string          `json:"status"`
		Comments []StoredComment `json:"comments"`
	}{Ok: true, Status: StatusChangesRequested, Comments: comments})

	result := ReviewResult{Status: StatusChangesRequested, Comments: make([]Comment, 0, len(comments))}
	for _, c := range comments {
		result.Comments = append(result.Comments, Comment{
			File: c.File, Line: c.Line, EndLine: c.EndLine,
			Side: c.Side, Quote: c.Quote, Body: c.Body, Stale: c.Stale,
		})
	}
	s.resolve(result)
}

func (s *server) handleClose(w http.ResponseWriter, r *http.Request) {
	if s.isResolved() {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	sess := s.sessionCopy()
	if sess.status != "open" {
		writeError(w, http.StatusConflict, "review_finished", "this review is already decided")
		return
	}
	if err := setSessionStatus(r.Context(), s.db, sess.id, StatusClosed, "", ""); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.sess.status = StatusClosed
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		Ok     bool   `json:"ok"`
		Status string `json:"status"`
	}{Ok: true, Status: StatusClosed})
	s.resolve(ReviewResult{Status: StatusClosed})
}

func (s *server) handleMarkViewed(w http.ResponseWriter, r *http.Request) {
	var req viewedRef
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.File == "" || req.Hash == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "file and hash are required")
		return
	}
	sess := s.sessionCopy()
	if err := markViewed(r.Context(), s.db, sess.id, req.File, req.Hash); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

func (s *server) handleUnmarkViewed(w http.ResponseWriter, r *http.Request) {
	var req viewedRef
	if !decodeJSON(w, r, &req) {
		return
	}
	sess := s.sessionCopy()
	if err := unmarkViewed(r.Context(), s.db, sess.id, req.File, req.Hash); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}

func (s *server) handleUnmarkAllViewed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Files []viewedRef `json:"files"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	sess := s.sessionCopy()
	if err := unmarkAllViewed(r.Context(), s.db, sess.id, req.Files); err != nil {
		writeError(w, http.StatusInternalServerError, "db_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, okResponse{Ok: true})
}
