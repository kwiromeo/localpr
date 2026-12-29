/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

package prreview

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T, repo, base, head string) *server {
	t.Helper()
	ctx := t.Context()
	if err := excludeLocalpr(ctx, repo); err != nil {
		t.Fatal(err)
	}
	db, err := openStore(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	baseSHA, err := branchSHA(ctx, repo, base)
	if err != nil {
		t.Fatal(err)
	}
	headSHA, err := branchSHA(ctx, repo, head)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := mergeBase(ctx, repo, base, head)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := runDiff(ctx, repo, base, head)
	if err != nil {
		t.Fatal(err)
	}
	id, err := newSessionID()
	if err != nil {
		t.Fatal(err)
	}
	sess := session{
		id: id, base: base, head: head,
		baseSHA: baseSHA, headSHA: headSHA, mergeBase: mb,
		patchHash: patchHash(patch), status: "open",
	}
	if err := insertSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	return &server{
		opts:     ReviewOptions{RepoPath: repo, BaseBranch: base, HeadBranch: head},
		root:     repo,
		token:    "test-token",
		db:       db,
		ctx:      ctx,
		sess:     sess,
		decision: make(chan ReviewResult, 1),
	}
}

func doAPI(
	t *testing.T,
	s *server,
	method, path, body string,
	mutate func(*http.Request),
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:1234"
	req.Header.Set(tokenHeader, s.token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

// mergeRepo has main with a.txt, and feature with a second line plus b.txt.
func mergeRepo(t *testing.T) string {
	t.Helper()
	repo := newRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "init")
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "a.txt", "one\ntwo\n")
	commitAll(t, repo, "feature work")
	writeFile(t, repo, "b.txt", "b\n")
	commitAll(t, repo, "add b")
	return repo
}

func TestMergeStrategies(t *testing.T) {
	const landMessage = "land it"
	cases := []struct {
		strategy Strategy
		subject  string
	}{
		{StrategyMerge, landMessage},
		{StrategySquash, landMessage},
		{StrategyRebase, "add b"},
	}
	for _, tc := range cases {
		t.Run(string(tc.strategy), func(t *testing.T) {
			repo := mergeRepo(t)
			s := newTestServer(t, repo, "main", "feature")
			body := `{"base":"main","head":"feature","strategy":"` + string(tc.strategy) +
				`","commitMessage":"` + landMessage + `","deleteHead":true}`
			rec := doAPI(t, s, http.MethodPost, "/api/merge", body, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("merge = %d: %s", rec.Code, rec.Body.String())
			}
			result := <-s.decision
			if result.Status != StatusMerged || result.Strategy != tc.strategy || result.MergeSHA == "" {
				t.Fatalf("result = %+v", result)
			}
			got := strings.TrimSpace(gitCmd(t, repo, "log", "-1", "--format=%s", "main"))
			if got != tc.subject {
				t.Errorf("log subject = %q, want %q", got, tc.subject)
			}
			if got := strings.TrimSpace(gitCmd(t, repo, "status", "--porcelain")); got != "" {
				t.Errorf("worktree not clean: %q", got)
			}
			if got := strings.TrimSpace(gitCmd(t, repo, "branch", "--list", "feature")); got != "" {
				t.Errorf("feature branch still exists: %q", got)
			}
		})
	}
}

func TestMergeKeepsHeadWhenAsked(t *testing.T) {
	repo := mergeRepo(t)
	s := newTestServer(t, repo, "main", "feature")
	body := `{"base":"main","head":"feature","strategy":"merge",` +
		`"commitMessage":"land","deleteHead":false}`
	rec := doAPI(t, s, http.MethodPost, "/api/merge", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge = %d: %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(gitCmd(t, repo, "branch", "--list", "feature")); got == "" {
		t.Error("feature branch was deleted despite deleteHead=false")
	}
}

func TestMergeDirty(t *testing.T) {
	repo := mergeRepo(t)
	s := newTestServer(t, repo, "main", "feature")
	body := `{"base":"main","head":"feature","strategy":"merge",` +
		`"commitMessage":"land","deleteHead":true}`

	// A modified tracked file.
	writeFile(t, repo, "a.txt", "one\ntwo\nthree\n")
	rec := doAPI(t, s, http.MethodPost, "/api/merge", body, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("merge with modified file = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[errorBody](t, rec).Error; got != "dirty_worktree" {
		t.Errorf("error = %q, want dirty_worktree", got)
	}

	gitCmd(t, repo, "checkout", "--", "a.txt")
	// An untracked file is just as dirty.
	writeFile(t, repo, "junk.txt", "junk\n")
	rec = doAPI(t, s, http.MethodPost, "/api/merge", body, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("merge with untracked file = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[errorBody](t, rec).Error; got != "dirty_worktree" {
		t.Errorf("error = %q, want dirty_worktree", got)
	}
}

func TestMergeConflict(t *testing.T) {
	repo := newRepo(t)
	writeFile(t, repo, "shared.txt", "shared = 1\n")
	commitAll(t, repo, "init")
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "shared.txt", "shared = 2\n")
	commitAll(t, repo, "feature edit")
	gitCmd(t, repo, "checkout", "-q", "main")
	writeFile(t, repo, "shared.txt", "shared = 3\n")
	commitAll(t, repo, "main edit")

	s := newTestServer(t, repo, "main", "feature")
	body := `{"base":"main","head":"feature","strategy":"merge",` +
		`"commitMessage":"land","deleteHead":true}`
	rec := doAPI(t, s, http.MethodPost, "/api/merge", body, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("merge = %d: %s", rec.Code, rec.Body.String())
	}
	failure := decodeBody[errorBody](t, rec)
	if failure.Error != "merge_conflict" {
		t.Fatalf("error = %q, want merge_conflict", failure.Error)
	}
	if len(failure.Files) != 1 || failure.Files[0] != "shared.txt" {
		t.Errorf("files = %v, want [shared.txt]", failure.Files)
	}
	if got := strings.TrimSpace(gitCmd(t, repo, "status", "--porcelain")); got != "" {
		t.Errorf("worktree not clean after abort: %q", got)
	}
	if got := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("HEAD = %q, want main", got)
	}
	select {
	case result := <-s.decision:
		t.Errorf("review resolved on a conflict: %+v", result)
	default:
	}
}

func TestCommentsAPI(t *testing.T) {
	repo := mergeRepo(t)
	s := newTestServer(t, repo, "main", "feature")

	// No token.
	rec := doAPI(t, s, http.MethodGet, "/api/diff", "", func(r *http.Request) {
		r.Header.Del(tokenHeader)
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", rec.Code)
	}

	// Foreign origin on a mutating call.
	comment := `{"file":"a.txt","side":"additions","startLine":2,"endLine":2,` +
		`"lineText":"two","quote":"two","body":"rename it"}`
	rec = doAPI(t, s, http.MethodPost, "/api/comments", comment, func(r *http.Request) {
		r.Header.Set("Origin", "http://evil.example")
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin = %d, want 403", rec.Code)
	}

	rec = doAPI(t, s, http.MethodPost, "/api/comments", comment, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create comment = %d: %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[StoredComment](t, rec)
	if created.ID == 0 || created.Line != 2 || created.Stale {
		t.Fatalf("created = %+v", created)
	}

	rec = doAPI(t, s, http.MethodGet, "/api/diff", "", nil)
	diff := decodeBody[diffResponse](t, rec)
	if len(diff.Comments) != 1 || diff.Comments[0].Body != "rename it" || diff.Comments[0].Line != 2 {
		t.Fatalf("diff comments = %+v", diff.Comments)
	}

	rec = doAPI(t, s, http.MethodPost, "/api/send", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("send = %d: %s", rec.Code, rec.Body.String())
	}
	result := <-s.decision
	if result.Status != StatusChangesRequested || len(result.Comments) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if result.Comments[0].File != "a.txt" || result.Comments[0].Body != "rename it" {
		t.Errorf("comment = %+v", result.Comments[0])
	}

	rec = doAPI(t, s, http.MethodPost, "/api/send", "", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second send = %d, want 409", rec.Code)
	}
	if got := decodeBody[errorBody](t, rec).Error; got != "review_finished" {
		t.Errorf("error = %q, want review_finished", got)
	}
}

func TestRetarget(t *testing.T) {
	repo := newRepo(t)
	writeFile(t, repo, "a.ts", "a\nb\nc\n")
	commitAll(t, repo, "init")
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "a.ts", "a\nB\nc\n")
	commitAll(t, repo, "feature edit")
	gitCmd(t, repo, "checkout", "-q", "main")
	gitCmd(t, repo, "checkout", "-q", "-b", "other")
	writeFile(t, repo, "c.ts", "other\n")
	commitAll(t, repo, "other edit")

	s := newTestServer(t, repo, "main", "feature")
	comment := `{"file":"a.ts","side":"additions","startLine":2,"endLine":2,` +
		`"lineText":"B","body":"rename"}`
	rec := doAPI(t, s, http.MethodPost, "/api/comments", comment, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create comment = %d: %s", rec.Code, rec.Body.String())
	}
	diff := decodeBody[diffResponse](t, doAPI(t, s, http.MethodGet, "/api/diff", "", nil))
	hash := diff.FileHashes["a.ts"]
	viewed := `{"file":"a.ts","hash":"` + hash + `"}`
	if rec := doAPI(t, s, http.MethodPost, "/api/viewed", viewed, nil); rec.Code != http.StatusOK {
		t.Fatalf("mark viewed = %d", rec.Code)
	}

	rec = doAPI(t, s, http.MethodPost, "/api/retarget", `{"headBranch":"other"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("retarget = %d: %s", rec.Code, rec.Body.String())
	}
	if head := s.sessionCopy().head; head != "other" {
		t.Fatalf("session head = %q, want other", head)
	}

	diff = decodeBody[diffResponse](t, doAPI(t, s, http.MethodGet, "/api/diff", "", nil))
	if diff.Revset != "git diff main...other" {
		t.Errorf("revset = %q", diff.Revset)
	}
	if _, still := diff.FileHashes["a.ts"]; still {
		t.Error("a.ts is still in the retargeted diff")
	}
	if _, ok := diff.FileHashes["c.ts"]; !ok {
		t.Error("c.ts missing from the retargeted diff")
	}
	if len(diff.Viewed) != 0 {
		t.Errorf("viewed = %v, want cleared", diff.Viewed)
	}
	if len(diff.Comments) != 1 || !diff.Comments[0].Stale {
		t.Errorf("comments = %+v, want the kept comment stale", diff.Comments)
	}
}
