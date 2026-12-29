/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import type { StoredComment } from './types.ts'

/** `a.ts:12` for one line, `a.ts:12-15` for a range. */
function location(comment: StoredComment): string {
  const lines =
    comment.endLine === comment.line
      ? `${comment.line}`
      : `${comment.line}-${comment.endLine}`
  return `${comment.file}:${lines}`
}

/** The saved comments as Markdown, in the order the page lists them, so a
 *  reviewer can hand the feedback to an agent or paste it into an editor.
 *  Outdated comments are marked rather than dropped: their text still says
 *  what the reviewer meant. */
export function formatReviewFeedback(comments: readonly StoredComment[]): string {
  const sections = comments.map((comment) => {
    // The quote hangs under its heading, the body below a blank line.
    const lines = [
      `### ${location(comment)} (${comment.side})${comment.stale ? ' (outdated)' : ''}`,
    ]
    // Quoted lines keep their own indentation, so code quotes read as code.
    const quote = comment.quote.trimEnd()
    if (quote) lines.push(...quote.split('\n').map((line) => `> ${line}`))
    if (comment.body) lines.push('', ...comment.body.split('\n'))
    return lines.join('\n')
  })
  return ['## Review feedback', ...sections].join('\n\n')
}
