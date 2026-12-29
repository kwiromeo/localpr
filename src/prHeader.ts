/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import type { MergeRequest, PrMeta, Strategy } from './shared/types.ts'

/** What the header shows for one mode, and which of its controls are live. */
export interface HeaderView {
  mode: PrMeta['mode']
  branch: {
    left: string
    right: string
    /** Worktree mode has nothing to retarget. */
    switchable: boolean
    disabled: boolean
  }
  commits: {
    visible: boolean
    label: string
  }
  merge: {
    visible: boolean
    /** The message box and delete-branch checkbox. */
    fieldsDisabled: boolean
    enabled: boolean
    disabledReason: string | null
  }
  requestChanges: {
    enabled: boolean
    disabledReason: string | null
  }
  /** Copying the saved comments out as Markdown, which reads local state
   *  only, so no request blocks it. */
  copyFeedback: {
    enabled: boolean
    disabledReason: string | null
  }
  close: {
    enabled: boolean
  }
}

/** The request flags and counts the header derives its controls from. */
export interface HeaderState {
  /** Any request in flight: retarget, merge, send, or close. */
  busy: boolean
  merging: boolean
  sending: boolean
  closing: boolean
  decided: boolean
  commentCount: number
  draftPresent: boolean
}

export const NO_COMMITS_REASON = 'No commits between base and head'
export const DRAFT_PRESENT_REASON = 'Add your comment first'
export const NO_COMMENTS_REASON = 'No saved comments to copy'

export function headerView(meta: PrMeta, state: HeaderState): HeaderView {
  const worktree = meta.mode === 'worktree'
  const noCommits = meta.aheadCount === 0
  const branchesDisabled = state.busy || state.decided
  return {
    mode: meta.mode,
    branch: worktree
      ? {
          left: meta.baseBranch,
          right: 'working tree',
          switchable: false,
          disabled: branchesDisabled,
        }
      : {
          left: meta.headBranch,
          right: meta.baseBranch,
          switchable: true,
          disabled: branchesDisabled,
        },
    commits: {
      visible: !worktree,
      label: `${meta.aheadCount} ${meta.aheadCount === 1 ? 'commit' : 'commits'}`,
    },
    merge: {
      visible: !worktree,
      fieldsDisabled: state.merging || state.decided,
      enabled: !worktree && !noCommits && !state.decided && !state.merging,
      disabledReason: !worktree && noCommits ? NO_COMMITS_REASON : null,
    },
    requestChanges: {
      enabled:
        state.commentCount > 0 && !state.draftPresent && !state.decided && !state.sending,
      disabledReason: state.draftPresent ? DRAFT_PRESENT_REASON : null,
    },
    copyFeedback: {
      enabled: state.commentCount > 0 && !state.busy && !state.decided,
      disabledReason: state.commentCount > 0 ? null : NO_COMMENTS_REASON,
    },
    close: { enabled: !state.decided && !state.closing },
  }
}

/** The payload one merge button click sends. */
export function mergeRequest(
  meta: PrMeta,
  message: string,
  deleteHead: boolean,
  strategy: Strategy,
): MergeRequest {
  return {
    base: meta.baseBranch,
    head: meta.headBranch,
    strategy,
    commitMessage: message,
    deleteHead,
  }
}
