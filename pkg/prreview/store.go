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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  base TEXT NOT NULL,
  head TEXT NOT NULL,
  base_sha TEXT NOT NULL,
  head_sha TEXT NOT NULL,
  merge_base TEXT NOT NULL,
  patch_hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('open','merged','changes_requested','closed')),
  strategy TEXT NOT NULL DEFAULT '',
  merge_sha TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS comments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  file TEXT NOT NULL,
  side TEXT NOT NULL CHECK (side IN ('additions','deletions')),
  anchor_rev TEXT NOT NULL,
  anchor_start INTEGER NOT NULL CHECK (anchor_start >= 1),
  anchor_end INTEGER NOT NULL CHECK (anchor_end >= anchor_start),
  anchor_before TEXT NOT NULL DEFAULT '',
  anchor_block TEXT NOT NULL,
  anchor_after TEXT NOT NULL DEFAULT '',
  quote TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL CHECK (length(body) > 0),
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS comments_session ON comments(session_id, id);
CREATE TABLE IF NOT EXISTS viewed (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  file TEXT NOT NULL,
  hash TEXT NOT NULL,
  PRIMARY KEY (session_id, file, hash)
);
CREATE TABLE IF NOT EXISTS repo_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

// storedComment is a comment's persisted anchor, before re-anchoring.
type storedComment struct {
	ID           int64
	File         string
	Side         string
	AnchorRev    string
	AnchorStart  int
	AnchorEnd    int
	AnchorBefore string
	AnchorBlock  string
	AnchorAfter  string
	Quote        string
	Body         string
	CreatedAt    string
}

func openStore(ctx context.Context, root string) (*sql.DB, error) {
	dir := filepath.Join(root, ".localpr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("localpr: cannot create %s: %w", dir, err)
	}
	dbPath := filepath.Join(dir, "reviews.db")
	dsn := "file:" + dbPath +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("localpr: cannot open %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("localpr: cannot open %s: %w", dbPath, err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("localpr: cannot create schema: %w", err)
	}
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE created_at < ?`, cutoff); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("localpr: cannot purge old sessions: %w", err)
	}
	return db, nil
}

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func nowStamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func insertSession(ctx context.Context, db *sql.DB, s session) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO sessions (id, base, head, base_sha, head_sha, merge_base,
			patch_hash, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'open', ?)`,
		s.id, s.base, s.head, s.baseSHA, s.headSHA, s.mergeBase, s.patchHash, nowStamp())
	return err
}

func updateSessionBranches(ctx context.Context, db *sql.DB, s session) error {
	_, err := db.ExecContext(ctx, `
		UPDATE sessions SET base = ?, head = ?, base_sha = ?, head_sha = ?, merge_base = ?, patch_hash = ?
		WHERE id = ?`,
		s.base, s.head, s.baseSHA, s.headSHA, s.mergeBase, s.patchHash, s.id)
	return err
}

func setSessionStatus(
	ctx context.Context,
	db *sql.DB,
	id, status, strategy, mergeSHA string,
) error {
	_, err := db.ExecContext(ctx, `
		UPDATE sessions SET status = ?, strategy = ?, merge_sha = ? WHERE id = ?`,
		status, strategy, mergeSHA, id)
	return err
}

func insertComment(
	ctx context.Context,
	db *sql.DB,
	sessionID string,
	c storedComment,
) (int64, error) {
	res, err := db.ExecContext(ctx, `
		INSERT INTO comments (session_id, file, side, anchor_rev, anchor_start, anchor_end,
		                      anchor_before, anchor_block, anchor_after, quote, body, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, c.File, c.Side, c.AnchorRev, c.AnchorStart, c.AnchorEnd,
		c.AnchorBefore, c.AnchorBlock, c.AnchorAfter, c.Quote, c.Body, nowStamp())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// deleteComment removes one comment in this session. Returns false when the
// id does not exist here.
func deleteComment(ctx context.Context, db *sql.DB, sessionID string, id int64) (bool, error) {
	res, err := db.ExecContext(
		ctx,
		`DELETE FROM comments WHERE session_id = ? AND id = ?`,
		sessionID, id,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func listComments(ctx context.Context, db *sql.DB, sessionID string) ([]storedComment, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, file, side, anchor_rev, anchor_start, anchor_end,
		       anchor_before, anchor_block, anchor_after, quote, body, created_at
		FROM comments WHERE session_id = ? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []storedComment
	for rows.Next() {
		var c storedComment
		if err := rows.Scan(&c.ID, &c.File, &c.Side, &c.AnchorRev, &c.AnchorStart, &c.AnchorEnd,
			&c.AnchorBefore, &c.AnchorBlock, &c.AnchorAfter, &c.Quote, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func loadViewed(ctx context.Context, db *sql.DB, sessionID string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT file, hash FROM viewed WHERE session_id = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	viewed := map[string]string{}
	for rows.Next() {
		var file, hash string
		if err := rows.Scan(&file, &hash); err != nil {
			return nil, err
		}
		viewed[file] = hash
	}
	return viewed, rows.Err()
}

func markViewed(ctx context.Context, db *sql.DB, sessionID, file, hash string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM viewed WHERE session_id = ? AND file = ?`,
		sessionID, file,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO viewed (session_id, file, hash) VALUES (?, ?, ?)`,
		sessionID, file, hash,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func unmarkViewed(ctx context.Context, db *sql.DB, sessionID, file, hash string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM viewed WHERE session_id = ? AND file = ? AND hash = ?`,
		sessionID, file, hash)
	return err
}

type viewedRef struct {
	File string `json:"file"`
	Hash string `json:"hash"`
}

func unmarkAllViewed(ctx context.Context, db *sql.DB, sessionID string, files []viewedRef) error {
	if len(files) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, f := range files {
		_, err := tx.ExecContext(
			ctx,
			`DELETE FROM viewed WHERE session_id = ? AND file = ? AND hash = ?`,
			sessionID, f.File, f.Hash,
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func getSetting(ctx context.Context, db *sql.DB, key string) (string, bool, error) {
	var value string
	err := db.QueryRowContext(ctx, `SELECT value FROM repo_settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func setSetting(ctx context.Context, db *sql.DB, key, value string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO repo_settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// validStrategy normalizes a strategy string from storage or a request.
func validStrategy(s string) (Strategy, bool) {
	switch Strategy(s) {
	case StrategyMerge, StrategySquash, StrategyRebase:
		return Strategy(s), true
	}
	return "", false
}

// lastStrategy reads the repo's last-used strategy, defaulting to merge.
func lastStrategy(ctx context.Context, db *sql.DB) Strategy {
	value, ok, err := getSetting(ctx, db, "last_strategy")
	if err != nil || !ok {
		return StrategyMerge
	}
	if s, ok := validStrategy(strings.TrimSpace(value)); ok {
		return s
	}
	return StrategyMerge
}
