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
	"errors"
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
