/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { spawnSync } from 'node:child_process'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test } from 'vitest'

// The plugin ships in `scripts/` and runs inside oxlint, so the only honest
// test drives the real CLI over real files: the cases that matter are the ones
// the parser has to classify, which a hand-built comment object cannot show.
const root = fileURLToPath(new URL('..', import.meta.url))
const oxlint = join(root, 'node_modules', '.bin', 'oxlint')
const plugin = fileURLToPath(
  new URL('../scripts/oxlint-comment-style.mjs', import.meta.url),
)
const RULE = 'local(comment-style)'

// Each fixture carries both configs, so a test can show the rule's width and
// the formatter's print width diverging, as they do in the repo.
function config(dir: string, { width = 80, printWidth = 92 } = {}) {
  return Promise.all([
    writeFile(join(dir, '.oxfmtrc.json'), JSON.stringify({ printWidth })),
    writeFile(
      join(dir, '.oxlintrc.json'),
      JSON.stringify({
        jsPlugins: [plugin],
        rules: { 'local/comment-style': ['error', { width }] },
      }),
    ),
  ])
}

type Diagnostic = { code: string; labels?: { span?: { line?: number } }[] }

// The diagnostics oxlint reported; a reported rule exits non-zero by design.
// The JSON reporter is asked for explicitly: the human reporters wrap the
// message, and recolor it, by terminal, which moves the line number around.
function lint(dir: string, ...args: string[]): Diagnostic[] {
  const result = spawnSync(
    oxlint,
    ['-c', join(dir, '.oxlintrc.json'), '--format=json', ...args, dir],
    { cwd: dir, encoding: 'utf8' },
  )
  const text = `${result.stdout ?? ''}${result.stderr ?? ''}`
  let parsed: { diagnostics?: Diagnostic[] }
  try {
    parsed = JSON.parse(text) as { diagnostics?: Diagnostic[] }
  } catch {
    throw new Error(`oxlint printed no JSON:\n${text}`)
  }
  return parsed.diagnostics ?? []
}

// The line numbers oxlint reported for the comment rule.
function reportedLines(diagnostics: Diagnostic[]): number[] {
  return diagnostics
    .filter((diagnostic) => diagnostic.code === RULE)
    .map((diagnostic) => diagnostic.labels?.[0]?.span?.line ?? -1)
}

const PROSE =
  'The plugin ships in scripts and runs inside oxlint, so the only honest test ' +
  'drives the real CLI over real files. The cases that matter are the ones the ' +
  'parser has to classify, and a hand-built comment object cannot show them.'

const FIXTURE = [
  '/*',
  ' * This Source Code Form is subject to the terms of the Mozilla Public',
  ' * License, v. 2.0. See the LICENSE file at the repository root.',
  ' */',
  '',
  '/** A doc comment keeps its shape. */',
  'export const doc = 1',
  '',
  '/*',
  '  A prose block that belongs on line comments.',
  '*/',
  'export const prose = 2',
  '',
  'export const trailing = 3 /* a trailing block stays */',
  '',
  '/*',
  `  ${PROSE}`,
  '*/',
  'export const wrapped = 4',
  '',
  'export function outer(flag: boolean) {',
  '  if (flag) {',
  '    /*',
  '      Nested prose that should align with the code.',
  '    */',
  '    return 5',
  '  }',
  '  return 6',
  '}',
].join('\n')

test('reports bare own-line blocks only', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'localpr-comment-style-'))
  try {
    await config(dir)
    await writeFile(join(dir, 'fixture.ts'), FIXTURE)
    // The license header, the JSDoc comment, and the trailing block stay; the
    // nested block and both prose blocks are reported.
    expect(reportedLines(lint(dir))).toStrictEqual([9, 16, 23])
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
})

test('rewrites a block into wrapped line comments', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'localpr-comment-style-'))
  try {
    await config(dir)
    const file = join(dir, 'fixture.ts')
    await writeFile(file, FIXTURE)
    lint(dir, '--fix')
    const fixed = await readFile(file, 'utf8')
    expect(fixed).toContain('// A prose block that belongs on line comments.')
    const lines = fixed.split('\n')
    const start = lines.findIndex((line) =>
      line.startsWith('// The plugin ships in scripts'),
    )
    const wrapped = []
    for (const line of lines.slice(start)) {
      if (!line.startsWith('// ')) break
      wrapped.push(line)
    }
    expect(wrapped.length).toBeGreaterThan(1)
    for (const line of wrapped) {
      expect(line.length).toBeLessThanOrEqual(80)
    }
    // Wrapping only moves words, so the paragraph reads the same.
    expect(wrapped.map((line) => line.slice(3)).join(' ')).toBe(PROSE)
    // The rewritten lines sit at the code's indentation, not the comment's
    // column measured twice.
    expect(fixed).toContain('    // Nested prose that should align with the code.')
    // JSDoc and the license header keep their delimiters.
    expect(fixed).toContain('/** A doc comment keeps its shape. */')
    expect(fixed).toContain(' * License, v. 2.0.')
    expect(reportedLines(lint(dir))).toStrictEqual([])
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
})

test('rewraps line comments over the configured width', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'localpr-comment-style-'))
  try {
    await config(dir)
    const file = join(dir, 'fixture.ts')
    await writeFile(file, [`// ${PROSE}`, 'export const long = 1'].join('\n'))
    expect(reportedLines(lint(dir))).toStrictEqual([1])
    lint(dir, '--fix')
    const fixed = await readFile(file, 'utf8')
    const comments = fixed.split('\n').filter((line) => line.startsWith('// '))
    expect(comments.length).toBeGreaterThan(1)
    for (const line of comments) {
      expect(line.length).toBeLessThanOrEqual(80)
    }
    expect(comments.map((line) => line.slice(3)).join(' ')).toBe(PROSE)
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
})

test('the rule width wins over the print width', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'localpr-comment-style-'))
  try {
    await config(dir, { width: 40, printWidth: 92 })
    const file = join(dir, 'fixture.ts')
    await writeFile(file, [`// ${PROSE}`, 'export const narrow = 1'].join('\n'))
    lint(dir, '--fix')
    const fixed = await readFile(file, 'utf8')
    const comments = fixed.split('\n').filter((text) => text.startsWith('// '))
    for (const text of comments) {
      expect(text.length).toBeLessThanOrEqual(40)
    }
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
})

test('a rule width wider than the print width leaves the line alone', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'localpr-comment-style-'))
  try {
    await config(dir, { width: 80, printWidth: 40 })
    const line = `// ${'word '.repeat(12).trim()}`
    await writeFile(join(dir, 'fixture.ts'), [line, 'export const ok = 1'].join('\n'))
    expect(reportedLines(lint(dir))).toStrictEqual([])
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
})
