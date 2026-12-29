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
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestReviewLifecycle(t *testing.T) {
	repo := mergeRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ready := make(chan string, 1)
	type outcome struct {
		result ReviewResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := Run(ctx, ReviewOptions{
			RepoPath:   repo,
			BaseBranch: "main",
			HeadBranch: "feature",
			Addr:       "127.0.0.1:0",
			OnReady:    func(pageURL string) { ready <- pageURL },
		})
		done <- outcome{result, err}
	}()

	var pageURL string
	select {
	case pageURL = <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("Run never reported a URL")
	}
	parsed, err := url.Parse(pageURL)
	if err != nil {
		t.Fatalf("bad URL %q: %v", pageURL, err)
	}
	token := strings.TrimPrefix(parsed.Fragment, "token=")
	if token == "" {
		t.Fatalf("URL %q has no token", pageURL)
	}

	body := `{"base":"main","head":"feature","strategy":"merge",` +
		`"commitMessage":"land","deleteHead":true}`
	req, err := http.NewRequest(
		http.MethodPost, "http://"+parsed.Host+"/api/merge", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(tokenHeader, token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("merge = %d", resp.StatusCode)
	}

	var out outcome
	select {
	case out = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after the decision")
	}
	if out.err != nil {
		t.Fatalf("Run error: %v", out.err)
	}
	if out.result.Status != StatusMerged ||
		out.result.Strategy != StrategyMerge ||
		out.result.MergeSHA == "" {
		t.Fatalf("result = %+v", out.result)
	}

	closed := false
	for range 50 {
		conn, err := net.DialTimeout("tcp", parsed.Host, 100*time.Millisecond)
		if err != nil {
			closed = true
			break
		}
		_ = conn.Close()
		time.Sleep(50 * time.Millisecond)
	}
	if !closed {
		t.Fatal("listener still accepts connections after Run returned")
	}
}

type runOutcome struct {
	result ReviewResult
	err    error
}

// startRun starts Run for opts and returns its base URL, its token, and a
// channel that yields its result once it stops.
func startRun(t *testing.T, opts ReviewOptions) (string, string, <-chan runOutcome) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	ready := make(chan string, 1)
	done := make(chan runOutcome, 1)
	opts.Addr = "127.0.0.1:0"
	opts.OpenBrowser = false
	opts.OnReady = func(url string) { ready <- url }
	go func() {
		result, err := Run(ctx, opts)
		done <- runOutcome{result: result, err: err}
	}()
	var pageURL string
	select {
	case pageURL = <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not report a URL")
	}
	parsed, err := url.Parse(pageURL)
	if err != nil {
		t.Fatalf("bad URL %q: %v", pageURL, err)
	}
	token := strings.TrimPrefix(parsed.Fragment, "token=")
	if token == "" {
		t.Fatalf("URL %q has no token", pageURL)
	}
	return "http://" + parsed.Host, token, done
}

func callAPI(t *testing.T, method, base, token, path, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(tokenHeader, token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp.StatusCode, data
}

func TestReviewSelectBranches(t *testing.T) {
	repo := mergeRepo(t)
	base, token, done := startRun(t, ReviewOptions{RepoPath: repo})

	status, body := callAPI(t, http.MethodGet, base, token, "/api/pr-meta", "")
	if status != http.StatusOK {
		t.Fatalf("pr-meta = %d: %s", status, body)
	}
	var meta prMetaResponse
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode pr-meta %q: %v", body, err)
	}
	if meta.BaseBranch != "" || meta.HeadBranch != "" {
		t.Fatalf("branches = %q..%q, want both empty", meta.BaseBranch, meta.HeadBranch)
	}
	if meta.CurrentBranch != "feature" {
		t.Fatalf("currentBranch = %q, want feature", meta.CurrentBranch)
	}
	if len(meta.Branches) != 2 {
		t.Fatalf("branches = %v, want main and feature", meta.Branches)
	}
	if len(meta.Commits) != 0 || meta.AheadCount != 0 {
		t.Fatalf("unselected meta reports commits: %+v", meta)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/diff", "")
	var failed errorBody
	if err := json.Unmarshal(body, &failed); err != nil {
		t.Fatalf("decode diff %q: %v", body, err)
	}
	if status != http.StatusConflict || failed.Error != "no_branches" {
		t.Fatalf("diff = %d %q, want 409 no_branches", status, failed.Error)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/retarget",
		`{"baseBranch":"main","headBranch":"feature"}`)
	if status != http.StatusOK {
		t.Fatalf("retarget = %d: %s", status, body)
	}
	status, body = callAPI(t, http.MethodGet, base, token, "/api/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff after retarget = %d: %s", status, body)
	}
	var diff diffResponse
	if err := json.Unmarshal(body, &diff); err != nil {
		t.Fatalf("decode diff %q: %v", body, err)
	}
	if !strings.Contains(diff.Patch, "b.txt") {
		t.Fatalf("patch has no b.txt: %q", diff.Patch)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/close", "")
	if status != http.StatusOK {
		t.Fatalf("close = %d: %s", status, body)
	}
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("Run error: %v", out.err)
		}
		if out.result.Status != StatusClosed {
			t.Fatalf("status = %q, want %q", out.result.Status, StatusClosed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after close")
	}
}

func TestPartialBranchLaunch(t *testing.T) {
	repo := mergeRepo(t)
	base, token, done := startRun(t, ReviewOptions{RepoPath: repo, BaseBranch: "main"})

	status, body := callAPI(t, http.MethodGet, base, token, "/api/pr-meta", "")
	if status != http.StatusOK {
		t.Fatalf("pr-meta = %d: %s", status, body)
	}
	var meta prMetaResponse
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode pr-meta %q: %v", body, err)
	}
	if meta.BaseBranch != "main" || meta.HeadBranch != "" {
		t.Fatalf("branches = %q..%q, want main..\"\"", meta.BaseBranch, meta.HeadBranch)
	}
	if meta.CurrentBranch != "feature" {
		t.Fatalf("currentBranch = %q, want feature", meta.CurrentBranch)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/diff", "")
	var failed errorBody
	if err := json.Unmarshal(body, &failed); err != nil {
		t.Fatalf("decode diff %q: %v", body, err)
	}
	if status != http.StatusConflict || failed.Error != "no_branches" {
		t.Fatalf("diff = %d %q, want 409 no_branches", status, failed.Error)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/close", "")
	if status != http.StatusOK {
		t.Fatalf("close = %d: %s", status, body)
	}
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("Run error: %v", out.err)
		}
		if out.result.Status != StatusClosed {
			t.Fatalf("status = %q, want %q", out.result.Status, StatusClosed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after close")
	}
}

func TestUncommittedFlagConflict(t *testing.T) {
	for _, opts := range []ReviewOptions{
		{Uncommitted: true, BaseBranch: "main"},
		{Uncommitted: true, HeadBranch: "main"},
	} {
		err := normalizeOptions(&opts)
		if err == nil || !strings.Contains(err.Error(), "--uncommitted cannot be combined") {
			t.Fatalf("normalizeOptions(%+v) error = %v", opts, err)
		}
	}
}

func TestUncommittedNoCommits(t *testing.T) {
	repo := newRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Run(ctx, ReviewOptions{
		RepoPath:    repo,
		Uncommitted: true,
		Addr:        "127.0.0.1:0",
	})
	if err == nil || !strings.Contains(err.Error(), "no commits to review") {
		t.Fatalf("Run error = %v", err)
	}
}

func TestReviewUncommitted(t *testing.T) {
	repo := mergeRepo(t)
	writeFile(t, repo, "a.txt", "one\ntwo\nthree\n")
	base, token, done := startRun(t, ReviewOptions{RepoPath: repo, Uncommitted: true})

	status, body := callAPI(t, http.MethodGet, base, token, "/api/pr-meta", "")
	if status != http.StatusOK {
		t.Fatalf("pr-meta = %d: %s", status, body)
	}
	var meta prMetaResponse
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode pr-meta %q: %v", body, err)
	}
	if meta.Mode != modeWorktree {
		t.Fatalf("mode = %q, want %q", meta.Mode, modeWorktree)
	}
	if meta.BaseBranch != "feature" || meta.HeadBranch != "feature" {
		t.Fatalf("branches = %q..%q, want feature..feature", meta.BaseBranch, meta.HeadBranch)
	}
	if len(meta.Commits) != 0 || meta.AheadCount != 0 {
		t.Fatalf("worktree meta reports commits: %+v", meta)
	}
	if meta.Shortstat == "" {
		t.Fatal("worktree meta has no shortstat")
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff = %d: %s", status, body)
	}
	var diff diffResponse
	if err := json.Unmarshal(body, &diff); err != nil {
		t.Fatalf("decode diff %q: %v", body, err)
	}
	if !strings.Contains(diff.Patch, "three") {
		t.Fatalf("patch has no working-tree line: %q", diff.Patch)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/comments",
		`{"file":"a.txt","side":"additions","startLine":3,"endLine":3,`+
			`"lineText":"three","body":"why three"}`)
	if status != http.StatusCreated {
		t.Fatalf("comment = %d: %s", status, body)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/comments", "")
	if status != http.StatusOK {
		t.Fatalf("comments = %d: %s", status, body)
	}
	var listed commentsResponse
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode comments %q: %v", body, err)
	}
	if len(listed.Comments) != 1 || listed.Comments[0].Stale ||
		listed.Comments[0].Line != 3 || listed.Comments[0].Side != "additions" {
		t.Fatalf("comments = %+v, want one fresh addition at line 3", listed.Comments)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/file-contents?path=a.txt", "")
	if status != http.StatusOK {
		t.Fatalf("file-contents = %d: %s", status, body)
	}
	var contents fileContentsResponse
	if err := json.Unmarshal(body, &contents); err != nil {
		t.Fatalf("decode file-contents %q: %v", body, err)
	}
	if contents.NewContents == nil || *contents.NewContents != "one\ntwo\nthree\n" {
		t.Fatalf("new contents = %v, want the working-tree file", contents.NewContents)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/merge",
		`{"base":"feature","head":"feature","strategy":"merge","commitMessage":"x"}`)
	var failed errorBody
	if err := json.Unmarshal(body, &failed); err != nil {
		t.Fatalf("decode merge %q: %v", body, err)
	}
	if status != http.StatusConflict || failed.Error != "worktree_review" {
		t.Fatalf("merge = %d %q, want 409 worktree_review", status, failed.Error)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/retarget",
		`{"baseBranch":"main","headBranch":"feature"}`)
	if err := json.Unmarshal(body, &failed); err != nil {
		t.Fatalf("decode retarget %q: %v", body, err)
	}
	if status != http.StatusConflict || failed.Error != "worktree_review" {
		t.Fatalf("retarget = %d %q, want 409 worktree_review", status, failed.Error)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/close", "")
	if status != http.StatusOK {
		t.Fatalf("close = %d: %s", status, body)
	}
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("Run error: %v", out.err)
		}
		if out.result.Status != StatusClosed {
			t.Fatalf("status = %q, want %q", out.result.Status, StatusClosed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after close")
	}
}

func TestWorktreeFromChooser(t *testing.T) {
	repo := mergeRepo(t)
	writeFile(t, repo, "a.txt", "one\ntwo\nthree\n")
	base, token, done := startRun(t, ReviewOptions{RepoPath: repo})

	status, body := callAPI(t, http.MethodGet, base, token, "/api/pr-meta", "")
	if status != http.StatusOK {
		t.Fatalf("pr-meta = %d: %s", status, body)
	}
	var meta prMetaResponse
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode pr-meta %q: %v", body, err)
	}
	if meta.Mode != modeBranches || meta.BaseBranch != "" || meta.HeadBranch != "" {
		t.Fatalf("chooser meta = %+v, want branches mode with no pair", meta)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/worktree", "")
	if status != http.StatusOK {
		t.Fatalf("worktree = %d: %s", status, body)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/pr-meta", "")
	if status != http.StatusOK {
		t.Fatalf("pr-meta after worktree = %d: %s", status, body)
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode pr-meta %q: %v", body, err)
	}
	if meta.Mode != modeWorktree || meta.BaseBranch != "feature" || meta.HeadBranch != "feature" {
		t.Fatalf("worktree meta = %+v, want worktree mode on feature", meta)
	}

	status, body = callAPI(t, http.MethodGet, base, token, "/api/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff = %d: %s", status, body)
	}
	var diff diffResponse
	if err := json.Unmarshal(body, &diff); err != nil {
		t.Fatalf("decode diff %q: %v", body, err)
	}
	if !strings.Contains(diff.Patch, "three") {
		t.Fatalf("patch has no working-tree line: %q", diff.Patch)
	}

	status, body = callAPI(t, http.MethodPost, base, token, "/api/close", "")
	if status != http.StatusOK {
		t.Fatalf("close = %d: %s", status, body)
	}
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("Run error: %v", out.err)
		}
		if out.result.Status != StatusClosed {
			t.Fatalf("status = %q, want %q", out.result.Status, StatusClosed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after close")
	}
}

func TestReviewCancel(t *testing.T) {
	repo := mergeRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := Run(ctx, ReviewOptions{
		RepoPath:   repo,
		BaseBranch: "main",
		HeadBranch: "feature",
		Addr:       "127.0.0.1:0",
		OnReady:    func(string) { cancel() },
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}
