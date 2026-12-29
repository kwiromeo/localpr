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
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Run serves the review page until the reviewer merges, requests changes,
// closes the review, or ctx is canceled.
func Run(ctx context.Context, opts ReviewOptions) (ReviewResult, error) {
	if err := normalizeOptions(&opts); err != nil {
		return ReviewResult{}, err
	}
	root, baseSHA, headSHA, err := reviewRevisions(ctx, opts)
	if err != nil {
		return ReviewResult{}, err
	}
	if err := excludeLocalpr(ctx, root); err != nil {
		return ReviewResult{}, err
	}
	db, err := openStore(ctx, root)
	if err != nil {
		return ReviewResult{}, err
	}
	defer func() { _ = db.Close() }()

	sess, err := newSession(ctx, db, root, opts, baseSHA, headSHA)
	if err != nil {
		return ReviewResult{}, err
	}
	return serveReview(ctx, opts, root, db, sess)
}

func normalizeOptions(opts *ReviewOptions) error {
	if opts.RepoPath == "" {
		opts.RepoPath = "."
	}
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(opts.Addr)
	if err != nil {
		return fmt.Errorf("localpr: bad address %q: %w", opts.Addr, err)
	}
	if !isLoopbackHost(host) {
		return fmt.Errorf(
			"localpr: address host must be loopback (localhost, 127.0.0.1, or ::1)")
	}
	if opts.BaseBranch == "" || opts.HeadBranch == "" {
		return errors.New("localpr: --base and --head are required")
	}
	if opts.BaseBranch == opts.HeadBranch {
		return errors.New("localpr: base and head must be different branches")
	}
	return nil
}

func reviewRevisions(ctx context.Context, opts ReviewOptions) (string, string, string, error) {
	root, err := repoRoot(ctx, opts.RepoPath)
	if err != nil {
		return "", "", "", err
	}
	for _, branch := range []string{opts.BaseBranch, opts.HeadBranch} {
		if !branchExists(ctx, root, branch) {
			return "", "", "", fmt.Errorf("localpr: no local branch %q", branch)
		}
	}
	baseSHA, err := branchSHA(ctx, root, opts.BaseBranch)
	if err != nil {
		return "", "", "", err
	}
	headSHA, err := branchSHA(ctx, root, opts.HeadBranch)
	if err != nil {
		return "", "", "", err
	}
	return root, baseSHA, headSHA, nil
}

func newSession(
	ctx context.Context,
	db *sql.DB,
	root string,
	opts ReviewOptions,
	baseSHA, headSHA string,
) (session, error) {
	mb, err := mergeBase(ctx, root, opts.BaseBranch, opts.HeadBranch)
	if err != nil {
		return session{}, err
	}
	patch, err := runDiff(ctx, root, opts.BaseBranch, opts.HeadBranch)
	if err != nil {
		return session{}, err
	}
	id, err := newSessionID()
	if err != nil {
		return session{}, fmt.Errorf("localpr: cannot generate a session id: %w", err)
	}
	sess := session{
		id:        id,
		base:      opts.BaseBranch,
		head:      opts.HeadBranch,
		baseSHA:   baseSHA,
		headSHA:   headSHA,
		mergeBase: mb,
		patchHash: patchHash(patch),
		status:    "open",
	}
	if err := insertSession(ctx, db, sess); err != nil {
		return session{}, fmt.Errorf("localpr: cannot record the session: %w", err)
	}
	return sess, nil
}

func serveReview(
	ctx context.Context,
	opts ReviewOptions,
	root string,
	db *sql.DB,
	sess session,
) (ReviewResult, error) {
	token, err := newToken()
	if err != nil {
		return ReviewResult{}, fmt.Errorf("localpr: cannot generate a token: %w", err)
	}
	ln, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("localpr: cannot listen on %s: %w", opts.Addr, err)
	}
	s := &server{
		opts:     opts,
		root:     root,
		token:    token,
		db:       db,
		ctx:      ctx,
		sess:     sess,
		decision: make(chan ReviewResult, 1),
	}
	httpSrv := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	url := "http://" + ln.Addr().String() + "/#token=" + token
	openReviewPage(opts, url)

	select {
	case result := <-s.decision:
		time.Sleep(1500 * time.Millisecond)
		shutdown(httpSrv)
		return result, nil
	case <-ctx.Done():
		shutdown(httpSrv)
		return ReviewResult{}, ctx.Err()
	case err := <-serveErr:
		shutdown(httpSrv)
		return ReviewResult{}, err
	}
}

func openReviewPage(opts ReviewOptions, url string) {
	if opts.OnReady != nil {
		opts.OnReady(url)
	}
	if opts.OpenBrowser {
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(os.Stderr, "localpr: cannot open a browser: %v\n", err)
		}
	}
}

func shutdown(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// newToken is a fresh 32-hex-character secret for one run.
func newToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// excludeLocalpr keeps .localpr/ out of git status before the database is
// created, so the clean-worktree merge preflight can pass.
func excludeLocalpr(ctx context.Context, root string) error {
	p, err := excludePath(ctx, root)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	content := string(data)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("localpr: cannot read %s: %w", p, err)
	}
	if !excludeContains(content) {
		if err := writeExclude(p, content); err != nil {
			return err
		}
	}
	if _, _, err := runGit(ctx, root, "check-ignore", "-q", ".localpr/reviews.db"); err != nil {
		return errors.New("localpr: cannot exclude .localpr/ from git status")
	}
	return nil
}

func excludePath(ctx context.Context, root string) (string, error) {
	stdout, _, err := runGit(ctx, root, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return "", fmt.Errorf("localpr: cannot locate .git/info/exclude: %w", err)
	}
	p := strings.TrimSpace(stdout)
	if p == "" {
		return "", errors.New("localpr: cannot exclude .localpr/ from git status")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return p, nil
}

func excludeContains(content string) bool {
	for line := range strings.SplitSeq(content, "\n") {
		if line == "/.localpr/" || line == ".localpr/" {
			return true
		}
	}
	return false
}

func writeExclude(p, content string) error {
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "/.localpr/\n"
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("localpr: cannot create %s: %w", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return fmt.Errorf("localpr: cannot write %s: %w", p, err)
	}
	return nil
}
