/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { describe, expect, it } from 'vitest'
import { formatReviewFeedback } from './shared/reviewFeedback.ts'
import type { StoredComment } from './shared/types.ts'

function comment(overrides: Partial<StoredComment> = {}): StoredComment {
  return {
    id: 1,
    file: 'a.ts',
    side: 'additions',
    line: 12,
    endLine: 12,
    quote: 'const TWO = 2',
    body: 'Please rename',
    stale: false,
    createdAt: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('formatReviewFeedback', () => {
  it('writes one single-line comment as a quote and a body', () => {
    expect(formatReviewFeedback([comment()])).toBe(
      [
        '## Review feedback',
        '',
        '### a.ts:12 (additions)',
        '> const TWO = 2',
        '',
        'Please rename',
      ].join('\n'),
    )
  })

  it('keeps a multiline quote and body verbatim', () => {
    expect(
      formatReviewFeedback([
        comment({
          side: 'deletions',
          line: 12,
          endLine: 15,
          quote: 'const one = 1\n  const two = 2',
          body: 'Drop the first line.\n\nRename the second.',
        }),
      ]),
    ).toBe(
      [
        '## Review feedback',
        '',
        '### a.ts:12-15 (deletions)',
        '> const one = 1',
        '>   const two = 2',
        '',
        'Drop the first line.',
        '',
        'Rename the second.',
      ].join('\n'),
    )
  })

  it('marks a stale comment and omits an empty quote', () => {
    expect(
      formatReviewFeedback([comment({ stale: true, quote: '', line: 7, endLine: 7 })]),
    ).toBe(
      [
        '## Review feedback',
        '',
        '### a.ts:7 (additions) (outdated)',
        '',
        'Please rename',
      ].join('\n'),
    )
  })

  it('separates comments in their displayed order', () => {
    expect(
      formatReviewFeedback([
        comment({ id: 1, file: 'a.ts', body: 'first' }),
        comment({
          id: 2,
          file: 'b.ts',
          line: 3,
          endLine: 3,
          quote: '',
          body: 'second',
        }),
      ]),
    ).toBe(
      [
        '## Review feedback',
        '',
        '### a.ts:12 (additions)',
        '> const TWO = 2',
        '',
        'first',
        '',
        '### b.ts:3 (additions)',
        '',
        'second',
      ].join('\n'),
    )
  })

  it('holds only the heading without comments', () => {
    expect(formatReviewFeedback([])).toBe('## Review feedback')
  })
})
