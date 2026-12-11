/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

// Package prreview serves a local pull-request review page for one pair of
// git branches and resolves once the reviewer merges, requests changes, or
// closes the review.
package prreview

import "context"

// Strategy is how a review's head branch is landed on its base branch.
type Strategy string

const (
	StrategyMerge  Strategy = "merge"
	StrategySquash Strategy = "squash"
	StrategyRebase Strategy = "rebase"
)

// Session and result statuses.
const (
	StatusMerged           = "merged"
	StatusChangesRequested = "changes_requested"
	StatusClosed           = "closed"
)

// ReviewOptions configures a review run.
type ReviewOptions struct {
	RepoPath    string
	BaseBranch  string
	HeadBranch  string
	Addr        string // default "127.0.0.1:0"; host must be loopback
	OpenBrowser bool
	OnReady     func(url string)
}

// Comment is a review comment resolved against the current diff.
type Comment struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	EndLine int    `json:"endLine"`
	Side    string `json:"side"` // "additions" | "deletions"
	Quote   string `json:"quote,omitempty"`
	Body    string `json:"body"`
	Stale   bool   `json:"stale,omitempty"`
}

// ReviewResult is what Run returns once the reviewer decides.
type ReviewResult struct {
	Status   string    `json:"status"`
	Strategy Strategy  `json:"strategy"`
	MergeSHA string    `json:"mergeSha"`
	Comments []Comment `json:"comments"`
}

// StoredComment is a comment as the page sees it, re-anchored to the current
// diff on every read.
type StoredComment struct {
	ID        int64  `json:"id"`
	File      string `json:"file"`
	Side      string `json:"side"`
	Line      int    `json:"line"`
	EndLine   int    `json:"endLine"`
	Quote     string `json:"quote"`
	Body      string `json:"body"`
	Stale     bool   `json:"stale"`
	CreatedAt string `json:"createdAt"`
}

// runContext is the subset of options Run needs after defaults are applied.
type runContext struct {
	options ReviewOptions
	// ctx bounds git work: Run passes its caller's context.
	ctx context.Context
}
