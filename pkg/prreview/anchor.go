/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

package prreview

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// errStaleDiff means the client's line text no longer matches the file.
var errStaleDiff = errors.New("stale diff")

// anchorCache holds one request's parsed file lines, keyed by revision, path,
// and side. Comments are few, so there is no global cache.
type anchorCache struct {
	ctx  context.Context
	root string
	sess session
	m    map[string]fileLines
}

type fileLines struct {
	ok    bool
	lines []string
}

func newAnchorCache(ctx context.Context, root string, sess session) *anchorCache {
	return &anchorCache{ctx: ctx, root: root, sess: sess, m: map[string]fileLines{}}
}

func (c *anchorCache) get(rev, path string, additions bool) ([]string, bool) {
	key := rev + "\x00" + path + "\x00" + strconv.FormatBool(additions)
	if entry, ok := c.m[key]; ok {
		return entry.lines, entry.ok
	}
	content, exists := c.sess.contentAt(c.ctx, c.root, rev, path, additions)
	if !exists {
		c.m[key] = fileLines{ok: false}
		return nil, false
	}
	lines := splitLines(content)
	c.m[key] = fileLines{ok: true, lines: lines}
	return lines, true
}

// splitLines splits file contents on newlines, dropping a single trailing
// empty element, and trims one trailing CR from every line.
func splitLines(content string) []string {
	lines := strings.Split(content, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	for i, line := range lines {
		lines[i] = normalizeLine(line)
	}
	return lines
}

func normalizeLine(line string) string {
	return strings.TrimSuffix(line, "\r")
}

// targetRev is the revision whose numbering the comment's side uses.
func targetRev(s session, side string) string {
	if side == "deletions" {
		return s.mergeBase
	}
	return s.headSHA
}

// captureAnchor validates a new comment against the target file and records
// the block and context used to find it again.
func captureAnchor(
	ctx context.Context,
	root string,
	s session,
	file, side string,
	start, end int,
	lineText, quote, body string,
) (storedComment, error) {
	rev := targetRev(s, side)
	content, ok := s.contentAt(ctx, root, rev, file, side == "additions")
	if !ok {
		return storedComment{}, errStaleDiff
	}
	lines := splitLines(content)
	if start < 1 || end < start || end > len(lines) {
		return storedComment{}, errStaleDiff
	}
	if normalizeLine(lines[start-1]) != normalizeLine(lineText) {
		return storedComment{}, errStaleDiff
	}
	blockEnd := end
	if maxBlock := start + 19; blockEnd > maxBlock {
		blockEnd = maxBlock
	}
	before := ""
	if start >= 2 {
		before = lines[start-2]
	}
	after := ""
	if end < len(lines) {
		after = lines[end]
	}
	return storedComment{
		File:         file,
		Side:         side,
		AnchorRev:    rev,
		AnchorStart:  start,
		AnchorEnd:    end,
		AnchorBefore: before,
		AnchorBlock:  strings.Join(lines[start-1:blockEnd], "\n"),
		AnchorAfter:  after,
		Quote:        quote,
		Body:         body,
	}, nil
}

// reanchor finds where a stored comment sits in the target revision's version
// of its file. It never rewrites the database: every read recomputes.
func reanchor(
	ctx context.Context,
	root string,
	s session,
	c storedComment,
	diffFiles []string,
	cache *anchorCache,
) (file string, line, endLine int, stale bool) {
	rev := targetRev(s, c.Side)
	block := anchorBlock(c)
	file, lines, ok := locateAnchorFile(rev, c, block, diffFiles, cache)
	if !ok {
		return c.File, c.AnchorStart, c.AnchorEnd, true
	}

	candidates := anchorCandidates(lines, block)
	if len(candidates) == 0 {
		return c.File, c.AnchorStart, c.AnchorEnd, true
	}
	if len(candidates) > 1 {
		if filtered := filterAnchorCandidates(candidates, lines, block, c); len(filtered) > 0 {
			candidates = filtered
		}
	}
	best := nearestAnchor(candidates, c.AnchorStart)
	start := best + 1
	resolvedEnd := start + (c.AnchorEnd - c.AnchorStart)
	if start < 1 || resolvedEnd > len(lines) {
		return c.File, c.AnchorStart, c.AnchorEnd, true
	}
	return file, start, resolvedEnd, false
}

func anchorBlock(c storedComment) []string {
	block := strings.Split(c.AnchorBlock, "\n")
	if len(block) == 1 && block[0] == "" {
		return nil
	}
	return block
}

func locateAnchorFile(
	rev string,
	c storedComment,
	block []string,
	diffFiles []string,
	cache *anchorCache,
) (string, []string, bool) {
	file := c.File
	lines, ok := cache.get(rev, file, c.Side == "additions")
	if ok {
		return file, lines, true
	}
	if c.Side != "additions" || len(block) == 0 {
		return c.File, nil, false
	}
	var matches []string
	for _, candidate := range diffFiles {
		candidateLines, present := cache.get(rev, candidate, true)
		if !present {
			continue
		}
		if len(consecutiveMatches(candidateLines, block)) == 1 {
			matches = append(matches, candidate)
		}
	}
	if len(matches) != 1 {
		return c.File, nil, false
	}
	file = matches[0]
	lines, ok = cache.get(rev, file, true)
	return file, lines, ok
}

func anchorCandidates(lines, block []string) []int {
	candidates := consecutiveMatches(lines, block)
	if len(candidates) > 0 || len(block) == 0 {
		return candidates
	}
	// A one-line block anchors by its own text, so re-indenting the line keeps
	// the comment on it; several matches are narrowed by the stored context.
	if len(block) == 1 {
		if single := singleLineMatches(lines, block[0]); len(single) > 0 {
			return single
		}
		return trimmedMatches(lines, block[0])
	}
	// A multi-line block falls back to its first line only when that line is
	// unique in the file. Otherwise an edited block would silently attach to an
	// unrelated line that happens to share, say, `        >`, and the comment
	// would never be reported as outdated.
	if single := singleLineMatches(lines, block[0]); len(single) == 1 {
		return single
	}
	if trimmed := trimmedMatches(lines, block[0]); len(trimmed) == 1 {
		return trimmed
	}
	return nil
}

func filterAnchorCandidates(
	candidates []int,
	lines, block []string,
	c storedComment,
) []int {
	filtered := make([]int, 0, len(candidates))
	for _, idx := range candidates {
		if anchorContextMatches(idx, lines, block, c) {
			filtered = append(filtered, idx)
		}
	}
	return filtered
}

func anchorContextMatches(idx int, lines, block []string, c storedComment) bool {
	if c.AnchorBefore != "" && (idx < 1 || lines[idx-1] != c.AnchorBefore) {
		return false
	}
	if c.AnchorAfter == "" {
		return true
	}
	afterIdx := idx + len(block)
	return afterIdx < len(lines) && lines[afterIdx] == c.AnchorAfter
}

func nearestAnchor(candidates []int, want int) int {
	best := candidates[0]
	bestDistance := absInt(best + 1 - want)
	for _, idx := range candidates[1:] {
		if d := absInt(idx + 1 - want); d < bestDistance {
			best, bestDistance = idx, d
		}
	}
	return best
}

// consecutiveMatches returns the 0-based starts where block occurs.
func consecutiveMatches(lines, block []string) []int {
	if len(block) == 0 || len(block) > len(lines) {
		return nil
	}
	var out []int
	for start := 0; start+len(block) <= len(lines); start++ {
		matched := true
		for j := range block {
			if lines[start+j] != block[j] {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, start)
		}
	}
	return out
}

func singleLineMatches(lines []string, text string) []int {
	var out []int
	for i, line := range lines {
		if line == text {
			out = append(out, i)
		}
	}
	return out
}

func trimmedMatches(lines []string, text string) []int {
	trimmed := strings.TrimSpace(text)
	var out []int
	for i, line := range lines {
		if strings.TrimSpace(line) == trimmed {
			out = append(out, i)
		}
	}
	return out
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// reanchorAll resolves every stored comment for one response.
func reanchorAll(
	ctx context.Context,
	root string,
	s session,
	stored []storedComment,
	diffFiles []string,
) []StoredComment {
	cache := newAnchorCache(ctx, root, s)
	out := make([]StoredComment, 0, len(stored))
	for _, c := range stored {
		file, line, endLine, stale := reanchor(ctx, root, s, c, diffFiles, cache)
		out = append(out, StoredComment{
			ID:        c.ID,
			File:      file,
			Side:      c.Side,
			Line:      line,
			EndLine:   endLine,
			Quote:     c.Quote,
			Body:      c.Body,
			Stale:     stale,
			CreatedAt: c.CreatedAt,
		})
	}
	return out
}
