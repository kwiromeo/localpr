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
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"localpr/internal/web"
)

const tokenHeader = "X-Localpr-Token"

type session struct {
	id, base, head, baseSHA, headSHA, mergeBase, patchHash, status string
	worktree                                                       bool
}

func (sess session) branchesSelected() bool { return sess.base != "" && sess.head != "" }

// patch is the patch this review shows: base...head, or HEAD against the
// working tree.
func (sess session) patch(ctx context.Context, root string) (string, error) {
	if sess.worktree {
		return runWorktreeDiff(ctx, root)
	}
	return runDiff(ctx, root, sess.base, sess.head)
}

// revset names the patch for the page: the empty-diff line and the page title.
func (sess session) revset() string {
	if sess.worktree {
		return "git diff HEAD"
	}
	return "git diff " + sess.base + "..." + sess.head
}

// contentAt reads path at rev, except on the additions side of a worktree
// review, which is the file as it sits in the working tree.
func (sess session) contentAt(
	ctx context.Context, root, rev, path string, additions bool,
) (string, bool) {
	if sess.worktree && additions {
		return worktreeFile(root, path)
	}
	return gitFileAt(ctx, root, rev, path)
}

// requireBranches answers 409 no_branches when the run has no pair yet.
func requireBranches(w http.ResponseWriter, sess session) bool {
	if sess.branchesSelected() {
		return true
	}
	writeError(w, http.StatusConflict, "no_branches", "select a base and head branch first")
	return false
}

type server struct {
	opts     ReviewOptions
	root     string
	token    string
	db       *sql.DB
	ctx      context.Context
	mu       sync.Mutex
	sess     session
	resolved bool
	decision chan ReviewResult
}

type errorBody struct {
	Error   string   `json:"error"`
	Message string   `json:"message,omitempty"`
	Files   []string `json:"files,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: code, Message: message})
}

func writeConflict(w http.ResponseWriter, files []string) {
	writeJSON(w, http.StatusConflict, errorBody{Error: "merge_conflict", Files: files})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return false
	}
	return true
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/diff", s.handleDiff)
	mux.HandleFunc("GET /api/diff-hash", s.handleDiffHash)
	mux.HandleFunc("GET /api/file-contents", s.handleFileContents)
	mux.HandleFunc("GET /api/comments", s.handleListComments)
	mux.HandleFunc("POST /api/comments", s.handleCreateComment)
	mux.HandleFunc("DELETE /api/comments/{id}", s.handleDeleteComment)
	mux.HandleFunc("GET /api/pr-meta", s.handlePrMeta)
	mux.HandleFunc("POST /api/retarget", s.handleRetarget)
	mux.HandleFunc("POST /api/worktree", s.handleWorktreeReview)
	mux.HandleFunc("POST /api/send", s.handleSend)
	mux.HandleFunc("POST /api/merge", s.handleMerge)
	mux.HandleFunc("POST /api/close", s.handleClose)
	mux.HandleFunc("GET /api/theme", s.handleGetTheme)
	mux.HandleFunc("POST /api/theme", s.handleSetTheme)
	mux.HandleFunc("GET /api/theme.js", s.handleThemeBootScript)
	mux.HandleFunc("POST /api/viewed", s.handleMarkViewed)
	mux.HandleFunc("DELETE /api/viewed", s.handleUnmarkViewed)
	mux.HandleFunc("DELETE /api/viewed-all", s.handleUnmarkAllViewed)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	mux.Handle("/", s.staticHandler())
	return s.guard(mux)
}

// guard requires the run's token on every API call (except the theme boot
// script, which a <script src> cannot give headers), and keeps other origins
// away from mutating calls.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.URL.Path != "/api/theme.js" && !tokenMatches(r.Header.Get(tokenHeader), s.token) {
				writeError(w, http.StatusUnauthorized, "unauthorized",
					"This page has no valid token. Open the URL localpr printed when it started.")
				return
			}
			switch r.Method {
			case http.MethodPost, http.MethodDelete, http.MethodPut, http.MethodPatch:
				if !mutationAllowed(r) {
					writeError(w, http.StatusForbidden, "forbidden", "request is not from this page")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func tokenMatches(given, token string) bool {
	if given == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1
}

func hostPart(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

func isLoopbackHost(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func mutationAllowed(r *http.Request) bool {
	if !isLoopbackHost(hostPart(r.Host)) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return u.Host == r.Host
}

func (s *server) staticHandler() http.Handler {
	sub := web.FS()
	files := http.FileServer(http.FS(sub))
	index, _ := fs.ReadFile(sub, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if f, err := sub.Open(p); err == nil {
			st, serr := f.Stat()
			_ = f.Close()
			if serr == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

func (s *server) sessionCopy() session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sess
}

func (s *server) isResolved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolved
}

// resolve publishes the first decision; later calls are ignored.
func (s *server) resolve(result ReviewResult) {
	s.mu.Lock()
	if s.resolved {
		s.mu.Unlock()
		return
	}
	s.resolved = true
	s.mu.Unlock()
	s.decision <- result
}
