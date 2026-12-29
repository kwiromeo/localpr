/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'

// oxlint plugin: comments are `//` lines within the configured width, which
// defaults to the formatter's print width. A bare block comment is rewritten as
// line comments, and a line comment run that overflows is rewrapped. JSDoc
// comments and the license header keep the shape their tools read.

// Without a formatter config, comments keep their old 80-column width.
const FALLBACK_WIDTH = 80

// The formatter's `printWidth`, read from the nearest `.oxfmtrc.json` above the
// working directory. oxfmt never reflows comment text, so the rule needs the
// number to hold comments to the same limit as the code.
function printWidth() {
  let dir = process.cwd()
  while (true) {
    try {
      const config = JSON.parse(readFileSync(join(dir, '.oxfmtrc.json'), 'utf8'))
      if (typeof config.printWidth === 'number') return config.printWidth
    } catch {
      // No config here, or not JSON; keep walking up.
    }
    const parent = dirname(dir)
    if (parent === dir) return FALLBACK_WIDTH
    dir = parent
  }
}

const PRINT_WIDTH = printWidth()

const LICENSE = 'This Source Code Form is subject to the terms of the Mozilla Public'

// Directives must keep their exact line, so a run containing one is left alone.
const DIRECTIVE = /^\s*(eslint|oxlint|@|prettier|#)/

// A comment's own lines, without the marker, the separator space, or trailing
// spaces.
function commentText(comment) {
  return comment.value.replace(/^\s?/, '').trimEnd()
}

function isOwnLine(source, comment) {
  return (
    source.lines[comment.loc.start.line - 1].slice(0, comment.loc.start.column).trim() ===
    ''
  )
}

// Own-line block comments that are not JSDoc, empty, or the license header.
function blockComments(source) {
  return source
    .getAllComments()
    .filter(
      (comment) =>
        comment.type === 'Block' &&
        !comment.value.startsWith('*') &&
        !comment.value.includes(LICENSE) &&
        comment.value.trim() !== '' &&
        isOwnLine(source, comment),
    )
}

// Runs of own-line line comments at one column, each on the line after the
// previous one.
function lineRuns(source) {
  const comments = source
    .getAllComments()
    .filter(
      (comment) =>
        comment.type === 'Line' &&
        !DIRECTIVE.test(comment.value) &&
        comment.value.trim() !== '' &&
        isOwnLine(source, comment),
    )
  const runs = []
  let run = []
  for (const comment of comments) {
    const previous = run.at(-1)
    if (
      previous &&
      comment.loc.start.line === previous.loc.start.line + 1 &&
      comment.loc.start.column === previous.loc.start.column
    ) {
      run.push(comment)
    } else {
      if (run.length > 0) runs.push(run)
      run = [comment]
    }
  }
  if (run.length > 0) runs.push(run)
  return runs
}

// Greedy fill, so a line grows until the next word would overflow.
function wrap(text, budget) {
  const lines = []
  let line = ''
  for (const word of text.split(/\s+/).filter(Boolean)) {
    if (line === '') line = word
    else if (line.length + 1 + word.length <= budget) line += ` ${word}`
    else {
      lines.push(line)
      line = word
    }
  }
  if (line !== '') lines.push(line)
  return lines
}

// The replacement for a run of line comments. The first line starts at the
// comment's own offset, which the file already indents; later lines carry the
// indentation themselves.
function indentOf(comment) {
  return ' '.repeat(comment.loc.start.column)
}

function joinLines(lines, indent) {
  return lines
    .map((line, index) => (index === 0 || line === '' ? line : indent + line))
    .join('\n')
}

const rule = {
  meta: {
    schema: [
      {
        type: 'object',
        properties: { width: { type: 'integer', minimum: 20 } },
        additionalProperties: false,
      },
    ],
    fixable: 'code',
    messages: {
      block: 'Block comments belong in `//` lines.',
      width: 'Comment lines exceed {{width}} columns.',
    },
  },
  create(context) {
    const source = context.sourceCode ?? context.getSourceCode()
    const width = context.options[0]?.width ?? PRINT_WIDTH
    const budgetOf = (comment) => width - comment.loc.start.column - 3

    return {
      Program() {
        for (const comment of blockComments(source)) {
          context.report({
            loc: comment.loc,
            messageId: 'block',
            fix: (fixer) => {
              const lines = comment.value
                .split('\n')
                .map((line) => line.replace(/^\s*\*?\s?/, '').trimEnd())
                .join('\n')
                .split(/\n\s*\n/)
                .map((paragraph) =>
                  paragraph
                    .split('\n')
                    .map((line) => line.trim())
                    .join(' ')
                    .trim(),
                )
                .filter(Boolean)
                .flatMap((paragraph) =>
                  wrap(paragraph, budgetOf(comment)).map((line) => `// ${line}`),
                )
              return fixer.replaceTextRange(
                comment.range,
                joinLines(lines, indentOf(comment)),
              )
            },
          })
        }
        for (const run of lineRuns(source)) {
          const longest = Math.max(
            ...run.map(
              (comment) => comment.loc.start.column + 3 + commentText(comment).length,
            ),
          )
          if (longest <= width) continue
          const first = run[0]
          const last = run.at(-1)
          const text = run.map(commentText).join(' ').replace(/\s+/g, ' ').trim()
          context.report({
            loc: { start: first.loc.start, end: last.loc.end },
            messageId: 'width',
            data: { width: String(width) },
            fix: (fixer) =>
              fixer.replaceTextRange(
                [first.range[0], last.range[1]],
                joinLines(
                  wrap(text, budgetOf(first)).map((line) => `// ${line}`),
                  indentOf(first),
                ),
              ),
          })
        }
      },
    }
  },
}

export default { meta: { name: 'local' }, rules: { 'comment-style': rule } }
