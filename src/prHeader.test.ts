/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { describe, expect, it } from 'vitest'
import {
  DRAFT_PRESENT_REASON,
  NO_COMMENTS_REASON,
  NO_COMMITS_REASON,
  headerView,
  mergeRequest,
  type HeaderState,
} from './prHeader.ts'
import type { PrMeta } from './shared/types.ts'

function meta(overrides: Partial<PrMeta> = {}): PrMeta {
  return {
    mode: 'branches',
    baseBranch: 'main',
    headBranch: 'feature',
    currentBranch: 'feature',
    branches: ['main', 'feature'],
    commits: [
      {
        sha: 'abc1234',
        subject: 'change two',
        author: 'a',
        relativeDate: '2 minutes ago',
      },
    ],
    shortstat: ' 1 file changed, 1 insertion(+)',
    defaultCommitMessage: 'change two',
    lastStrategy: 'merge',
    aheadCount: 1,
    ...overrides,
  }
}

function state(overrides: Partial<HeaderState> = {}): HeaderState {
  return {
    busy: false,
    merging: false,
    sending: false,
    closing: false,
    decided: false,
    commentCount: 1,
    draftPresent: false,
    ...overrides,
  }
}

describe('headerView', () => {
  it('labels a branch review with its head and base', () => {
    const view = headerView(meta(), state())
    expect(view.mode).toBe('branches')
    expect(view.branch).toEqual({
      left: 'feature',
      right: 'main',
      switchable: true,
      disabled: false,
    })
    expect(view.commits).toEqual({ visible: true, label: '1 commit' })
    expect(view.merge).toEqual({
      visible: true,
      fieldsDisabled: false,
      enabled: true,
      disabledReason: null,
    })
    expect(view.requestChanges.enabled).toBe(true)
    expect(view.close.enabled).toBe(true)
  })

  it('labels a worktree review with its branch and the working tree', () => {
    const view = headerView(meta({ mode: 'worktree', aheadCount: 0 }), state())
    expect(view.mode).toBe('worktree')
    expect(view.branch).toEqual({
      left: 'main',
      right: 'working tree',
      switchable: false,
      disabled: false,
    })
    expect(view.commits.visible).toBe(false)
    expect(view.merge.visible).toBe(false)
    expect(view.merge.disabledReason).toBeNull()
    // Reviewing still works; only merging and retargeting are gone.
    expect(view.requestChanges.enabled).toBe(true)
  })

  it('pluralizes the commit count', () => {
    expect(headerView(meta({ aheadCount: 2 }), state()).commits.label).toBe('2 commits')
    expect(headerView(meta({ aheadCount: 0 }), state()).commits.label).toBe('0 commits')
  })

  it('disables merging when the branches share no commits', () => {
    const view = headerView(meta({ aheadCount: 0 }), state())
    expect(view.merge.enabled).toBe(false)
    expect(view.merge.disabledReason).toBe(NO_COMMITS_REASON)
    expect(view.merge.fieldsDisabled).toBe(false)
  })

  it('disables the branch pickers while a request runs or the review is decided', () => {
    expect(headerView(meta(), state({ busy: true })).branch.disabled).toBe(true)
    expect(headerView(meta(), state({ decided: true })).branch.disabled).toBe(true)
    expect(headerView(meta(), state()).branch.disabled).toBe(false)
  })

  it('leaves Request Changes off without a comment or while a draft is open', () => {
    const noComments = headerView(meta(), state({ commentCount: 0 }))
    expect(noComments.requestChanges.enabled).toBe(false)
    expect(noComments.requestChanges.disabledReason).toBeNull()

    const draft = headerView(meta(), state({ draftPresent: true }))
    expect(draft.requestChanges.enabled).toBe(false)
    expect(draft.requestChanges.disabledReason).toBe(DRAFT_PRESENT_REASON)
  })

  it('enables copying feedback only while saved comments exist and the review is live', () => {
    expect(headerView(meta(), state()).copyFeedback).toEqual({
      enabled: true,
      disabledReason: null,
    })

    const none = headerView(meta(), state({ commentCount: 0 })).copyFeedback
    expect(none.enabled).toBe(false)
    expect(none.disabledReason).toBe(NO_COMMENTS_REASON)

    // A draft is not a saved comment, but it does not hide the saved ones.
    expect(headerView(meta(), state({ draftPresent: true })).copyFeedback.enabled).toBe(
      true,
    )
    expect(headerView(meta(), state({ busy: true })).copyFeedback.enabled).toBe(false)
    expect(headerView(meta(), state({ decided: true })).copyFeedback.enabled).toBe(false)
    // Reviewing the working tree has comments too.
    expect(
      headerView(meta({ mode: 'worktree', aheadCount: 0 }), state()).copyFeedback.enabled,
    ).toBe(true)
  })

  it('disables each action only while its own request runs', () => {
    expect(headerView(meta(), state({ sending: true })).requestChanges.enabled).toBe(false)
    // Sending comments does not block merging, matching the server's checks.
    expect(headerView(meta(), state({ sending: true })).merge.enabled).toBe(true)

    const merging = headerView(meta(), state({ merging: true }))
    expect(merging.merge.fieldsDisabled).toBe(true)
    expect(merging.merge.enabled).toBe(false)
    expect(merging.requestChanges.enabled).toBe(true)

    const closing = headerView(meta(), state({ closing: true }))
    expect(closing.close.enabled).toBe(false)
    expect(closing.merge.fieldsDisabled).toBe(false)
  })

  it('locks the header once the review is decided', () => {
    const view = headerView(meta(), state({ decided: true, busy: true }))
    expect(view.branch.disabled).toBe(true)
    expect(view.merge.fieldsDisabled).toBe(true)
    expect(view.merge.enabled).toBe(false)
    expect(view.requestChanges.enabled).toBe(false)
    expect(view.close.enabled).toBe(false)
  })
})

describe('mergeRequest', () => {
  it('carries the chosen branches, message, strategy, and delete choice', () => {
    expect(mergeRequest(meta(), 'land it', false, 'squash')).toEqual({
      base: 'main',
      head: 'feature',
      strategy: 'squash',
      commitMessage: 'land it',
      deleteHead: false,
    })
  })
})
