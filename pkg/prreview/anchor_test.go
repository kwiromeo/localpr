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
	"testing"
)

func TestAnchorReanchor(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	writeFile(t, repo, "a.ts", "a\nb\nc\n")
	commitAll(t, repo, "init")
	mainSHA, err := branchSHA(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "a.ts", "a\nb2\nc\n")
	commitAll(t, repo, "change b")

	headSHA, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess := session{
		base: "main", head: "feature", baseSHA: mainSHA, headSHA: headSHA, mergeBase: mainSHA,
	}

	comment, err := captureAnchor(ctx, repo, sess, "a.ts", "additions", 2, 2, "b2", "b2", "rename b")
	if err != nil {
		t.Fatal(err)
	}
	if comment.AnchorStart != 2 || comment.AnchorEnd != 2 || comment.AnchorBlock != "b2" {
		t.Fatalf("captured anchor = %+v", comment)
	}

	// A line inserted above moves the comment down one.
	writeFile(t, repo, "a.ts", "new\na\nb2\nc\n")
	commitAll(t, repo, "insert above")
	nextHead, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess.headSHA = nextHead
	file, line, endLine, stale := reanchor(
		ctx, repo, sess, comment, []string{"a.ts"}, newAnchorCache(ctx, repo, sess))
	if stale || file != "a.ts" || line != 3 || endLine != 3 {
		t.Fatalf(
			"reanchor after insert = (%q, %d, %d, %v), want (a.ts, 3, 3, false)",
			file, line, endLine, stale)
	}

	// Deleting the commented line makes it stale.
	writeFile(t, repo, "a.ts", "new\na\nc\n")
	commitAll(t, repo, "delete b2")
	lastHead, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess.headSHA = lastHead
	_, line, endLine, stale = reanchor(
		ctx, repo, sess, comment, []string{"a.ts"}, newAnchorCache(ctx, repo, sess))
	if !stale {
		t.Fatal("reanchor after delete = fresh, want stale")
	}
	if line != 2 || endLine != 2 {
		t.Fatalf("stale position = (%d, %d), want the stored (2, 2)", line, endLine)
	}
}

func TestCaptureAnchorRejectsStaleText(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	writeFile(t, repo, "a.ts", "a\nb\nc\n")
	commitAll(t, repo, "init")
	mainSHA, err := branchSHA(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "a.ts", "a\nB\nc\n")
	commitAll(t, repo, "change b")
	headSHA, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess := session{
		base: "main", head: "feature", baseSHA: mainSHA, headSHA: headSHA, mergeBase: mainSHA,
	}
	if _, err := captureAnchor(
		ctx, repo, sess, "a.ts", "additions", 2, 2, "b", "", "x",
	); err != errStaleDiff {
		t.Fatalf("capture with old text = %v, want errStaleDiff", err)
	}
}
