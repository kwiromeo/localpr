/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

// This file has no run-time imports, so importing a type or constant from it
// loads nothing else.

/** The header every API request carries the per-run token in. The page gets
 *  the token from the `#token=` fragment of the URL localpr prints and opens. */
export const TOKEN_HEADER = 'X-Localpr-Token'

export const THEME_MODES: readonly ThemeMode[] = ['light', 'dark', 'system']
export type ThemeMode = 'light' | 'dark' | 'system'

export interface ThemeResponse {
  theme: ThemeMode
}

export type Strategy = 'merge' | 'squash' | 'rebase'
export type Side = 'additions' | 'deletions'

/** A review comment as the server re-anchored it into the current diff. */
export interface StoredComment {
  id: number
  file: string
  side: Side
  line: number
  endLine: number
  quote: string
  body: string
  /** The anchor no longer resolves against the current diff. */
  stale: boolean
  createdAt: string
}

export type ViewedMap = Record<string, string>
export type FileHashes = Record<string, string>

export interface DiffResponse {
  patch: string
  revset: string
  repo: string
  cwd: string
  fileHashes: FileHashes
  patchHash: string
  tabSize: number
  viewed: ViewedMap
  generated: string[]
  comments: StoredComment[]
}

export interface DiffHashResponse {
  hash: string
}

export interface FileContentsResponse {
  oldContents: string | null
  newContents: string | null
}

export interface PrCommit {
  sha: string
  subject: string
  author: string
  relativeDate: string
}

export interface PrMeta {
  mode: 'branches' | 'worktree'
  baseBranch: string
  headBranch: string
  currentBranch: string
  branches: string[]
  commits: PrCommit[]
  shortstat: string
  defaultCommitMessage: string
  lastStrategy: Strategy
  aheadCount: number
}

export interface CommentRequest {
  file: string
  side: Side
  startLine: number
  endLine: number
  lineText: string
  quote?: string
  body: string
}

export interface MergeRequest {
  base: string
  head: string
  strategy: Strategy
  commitMessage: string
  deleteHead: boolean
}

export interface MergeResponse {
  status: 'merged'
  strategy: Strategy
  mergeSha: string
}

export interface ConflictResponse {
  error: 'merge_conflict'
  files: string[]
}

export interface ErrorResponse {
  error: string
  message?: string
  files?: string[]
}

export interface OkResponse {
  ok: true
}
