/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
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

func TestAnchorReanchorEditedBlock(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	// `return (` appears twice, as JSX brackets and closings do in a real file.
	writeFile(t, repo, "a.ts", "return (\n  value\n)\n}\nreturn (\n  other\n)\n")
	commitAll(t, repo, "init")
	mainSHA, err := branchSHA(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "a.ts", "return (\n  value\n)\n}\nreturn (\n  other\n)\n// tweak\n")
	commitAll(t, repo, "tweak")
	headSHA, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess := session{
		base: "main", head: "feature", baseSHA: mainSHA, headSHA: headSHA, mergeBase: mainSHA,
	}
	comment, err := captureAnchor(
		ctx, repo, sess, "a.ts", "additions", 1, 3, "return (", "return (\n  value\n)", "note")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, stale := reanchor(
		ctx, repo, sess, comment, []string{"a.ts"}, newAnchorCache(ctx, repo, sess)); stale {
		t.Fatal("unedited block = stale, want fresh")
	}

	// Editing inside the commented lines breaks the block. Its first line is
	// not unique, so the comment must be reported as outdated rather than moved
	// onto the other `return (`.
	writeFile(t, repo, "a.ts", "return (\n  changed\n)\n}\nreturn (\n  other\n)\n")
	commitAll(t, repo, "edit block")
	nextHead, err := branchSHA(ctx, repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	sess.headSHA = nextHead
	_, line, endLine, stale := reanchor(
		ctx, repo, sess, comment, []string{"a.ts"}, newAnchorCache(ctx, repo, sess))
	if !stale {
		t.Fatalf("edited block = fresh at (%d, %d), want stale", line, endLine)
	}
	if line != 1 || endLine != 3 {
		t.Fatalf("stale position = (%d, %d), want the stored (1, 3)", line, endLine)
	}
}

func TestAnchorCandidates(t *testing.T) {
	// A one-line block follows its text even when the indentation changed.
	oneLine := []string{"\treturn (", "}", "  return (", "done"}
	got := anchorCandidates(oneLine, []string{"return ("})
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Fatalf("one-line candidates = %v, want [0 2]", got)
	}

	// Several exact matches stay; the stored context narrows them later.
	if got := anchorCandidates([]string{"}", "x", "}"}, []string{"}"}); len(got) != 2 {
		t.Fatalf("repeated one-line candidates = %v, want two", got)
	}

	// An edited multi-line block whose first line is unique moves with it.
	block := []string{"func foo() {", "  original", "}"}
	lines := []string{"a", "func foo() {", "  edited", "}", "b"}
	if got := anchorCandidates(lines, block); len(got) != 1 || got[0] != 1 {
		t.Fatalf("unique first line = %v, want [1]", got)
	}

	// An edited multi-line block whose first line is everywhere is stale rather
	// than silently moved onto an unrelated line.
	ambiguous := []string{
		"a", "        >", "        </button>",
		"b", "        >", "        </button>",
	}
	block = []string{"        >", "          Copy feedback", "        </button>"}
	if got := anchorCandidates(ambiguous, block); len(got) != 0 {
		t.Fatalf("ambiguous first line = %v, want none", got)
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
