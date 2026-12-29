/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { execFileSync, spawn } from 'node:child_process'
import { mkdtemp, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { ChildProcess } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'

const binary = join(process.cwd(), 'bin', 'localpr')

function git(repo: string, args: string[]): string {
  return execFileSync('git', args, { cwd: repo, encoding: 'utf8' })
}

async function initRepo(): Promise<string> {
  const repo = await mkdtemp(join(tmpdir(), 'localpr-e2e-'))
  git(repo, ['init', '-q', '-b', 'main'])
  git(repo, ['config', 'user.email', 'a@b'])
  git(repo, ['config', 'user.name', 'a'])
  return repo
}

async function makeRepo(): Promise<string> {
  const repo = await initRepo()
  await writeFile(join(repo, 'a.ts'), 'const one = 1\nconst two = 2\nconst three = 3\n')
  git(repo, ['add', 'a.ts'])
  git(repo, ['commit', '-q', '-m', 'init'])
  git(repo, ['checkout', '-q', '-b', 'feature'])
  await writeFile(join(repo, 'a.ts'), 'const one = 1\nconst TWO = 2\nconst three = 3\n')
  git(repo, ['commit', '-qam', 'change two'])
  await writeFile(
    join(repo, 'a.ts'),
    'const one = 1\nconst TWO = 2\nconst three = 3\nconst four = 4\n',
  )
  git(repo, ['commit', '-qam', 'add four'])
  git(repo, ['checkout', '-q', 'main'])
  return repo
}

async function makeConflictRepo(): Promise<string> {
  const repo = await initRepo()
  await writeFile(join(repo, 'shared.txt'), 'shared = 1\n')
  git(repo, ['add', 'shared.txt'])
  git(repo, ['commit', '-q', '-m', 'init'])
  git(repo, ['checkout', '-q', '-b', 'feature'])
  await writeFile(join(repo, 'shared.txt'), 'shared = 2\n')
  git(repo, ['commit', '-qam', 'feature edit'])
  git(repo, ['checkout', '-q', 'main'])
  await writeFile(join(repo, 'shared.txt'), 'shared = 3\n')
  git(repo, ['commit', '-qam', 'main edit'])
  return repo
}

interface App {
  proc: ChildProcess
  url: string
  token: string
  exited: Promise<number | null>
  stdout: () => string
}

async function startApp(
  repo: string,
  branches: string[] = ['--base', 'main', '--head', 'feature'],
): Promise<App> {
  const proc = spawn(binary, ['--repo', repo, ...branches, '--open=false'], {
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  let out = ''
  let err = ''
  proc.stdout!.on('data', (chunk) => {
    out += String(chunk)
  })
  proc.stderr!.on('data', (chunk) => {
    err += String(chunk)
  })
  const exit = Promise.withResolvers<number | null>()
  proc.on('exit', (code) => exit.resolve(code))
  const exited = exit.promise

  const ready = Promise.withResolvers<string>()
  const timer = setTimeout(
    () => ready.reject(new Error(`no URL from localpr: ${err || out}`)),
    20_000,
  )
  const check = () => {
    const line = out.split('\n').find((l) => l.startsWith('http://127.0.0.1:'))
    if (line) {
      clearTimeout(timer)
      ready.resolve(line.trim())
    }
  }
  proc.stdout!.on('data', check)
  proc.on('exit', (code) => {
    clearTimeout(timer)
    ready.reject(new Error(`localpr exited ${code}: ${err || out}`))
  })
  check()
  const url = await ready.promise
  const token = new URL(url.replace('#', '?')).searchParams.get('token')!
  return { proc, url, token, exited, stdout: () => out }
}

function stopApp(app: App) {
  if (app.proc.exitCode === null) app.proc.kill('SIGTERM')
}

/** One review comment on the first changed line, saved. */
async function addComment(page: Page, body: string) {
  // The shortcuts need the diff on screen: `j` places the cursor, `c` opens the
  // form on it.
  await expect(page.locator('.diff-container')).toBeVisible()
  await page.keyboard.press('j')
  await page.keyboard.press('c')
  const form = page.getByPlaceholder(/Leave a review comment/)
  await expect(form).toBeVisible()
  await form.fill(body)
  await page.getByRole('button', { name: 'Add comment' }).click()
  await expect(page.locator('.comment-annotation')).toContainText(body)
}

function resultOf(app: App) {
  const lines = app.stdout().trim().split('\n')
  return JSON.parse(lines[lines.length - 1]!) as {
    status: string
    mergeSha?: string
    comments?: { file: string; side: string; body: string }[]
  }
}

test('comment, then Request Changes', async ({ page }) => {
  const repo = await makeRepo()
  const app = await startApp(repo)
  try {
    await page.goto(app.url)
    await expect(page.locator('.pr-header')).toContainText('feature')
    await expect(page.locator('.pr-header')).toContainText('main')
    await expect(page.locator('.pr-commits summary')).toHaveText('2 commits')

    await page.keyboard.press('j')
    await page.keyboard.press('c')
    const form = page.getByPlaceholder(/Leave a review comment/)
    await expect(form).toBeVisible()
    await form.fill('Please rename')
    await page.getByRole('button', { name: 'Add comment' }).click()

    await expect(page.locator('.comment-annotation')).toContainText('Please rename')
    const changes = page.locator('.request-changes')
    await expect(changes).toBeEnabled()
    await expect(changes).toContainText('1')
    await changes.click()

    await expect(page.locator('.decision-overlay')).toContainText('Changes requested')
    expect(await app.exited).toBe(0)
    const result = resultOf(app)
    expect(result.status).toBe('changes_requested')
    expect(result.comments?.[0]).toMatchObject({
      file: 'a.ts',
      side: 'additions',
      body: 'Please rename',
    })
  } finally {
    stopApp(app)
  }
})

test('merge the head branch', async ({ page }) => {
  const repo = await makeRepo()
  const app = await startApp(repo)
  try {
    await page.goto(app.url)
    await page.getByRole('button', { name: 'Merge pull request' }).click()
    await expect(page.locator('.decision-overlay')).toContainText('Merged')

    expect(await app.exited).toBe(0)
    const result = resultOf(app)
    expect(result.status).toBe('merged')
    expect(result.mergeSha).toBeTruthy()
    expect(git(repo, ['log', '-1', '--format=%s', 'main']).trim()).toBe('change two')
    expect(git(repo, ['branch', '--list', 'feature']).trim()).toBe('')
  } finally {
    stopApp(app)
  }
})

test('choose branches at startup', async ({ page }) => {
  const repo = await makeRepo()
  const app = await startApp(repo, [])
  try {
    await page.setViewportSize({ width: 1471, height: 783 })
    await page.goto(app.url)
    const heading = page.getByRole('heading', {
      name: 'Choose branches to review',
    })
    await expect(heading).toBeVisible()

    // The branch row is centered on the heading, not just inside the column.
    const row = page.locator('.branch-chooser .pr-branches')
    await expect
      .poll(async () => {
        const [h, r] = await Promise.all([heading.boundingBox(), row.boundingBox()])
        return Math.abs(h!.x + h!.width / 2 - (r!.x + r!.width / 2))
      })
      .toBeLessThanOrEqual(1)

    // The row wraps instead of overflowing a phone-sized page.
    await page.setViewportSize({ width: 380, height: 700 })
    await expect
      .poll(async () => page.evaluate(() => document.documentElement.scrollWidth))
      .toBeLessThanOrEqual(380)
    const narrow = (await row.boundingBox())!
    expect(narrow.x).toBeGreaterThanOrEqual(0)
    expect(narrow.x + narrow.width).toBeLessThanOrEqual(380)
    await page.setViewportSize({ width: 1471, height: 783 })
    // The run ends on `main`, so the page preselects it as the head.
    await expect(page.getByLabel('Head branch')).toHaveValue('main')

    // A side holds one branch only: picking it as the base clears the head.
    await page.getByLabel('Base branch').selectOption('main')
    await expect(page.getByLabel('Head branch')).toHaveValue('')

    await page.getByLabel('Head branch').selectOption('feature')
    await page.getByRole('button', { name: 'Start review' }).click()

    await expect(page.locator('.pr-header')).toContainText('feature')
    await expect(page.locator('.pr-header')).toContainText('main')
    await expect(page.locator('.pr-commits summary')).toHaveText('2 commits')
  } finally {
    stopApp(app)
  }
})

test('close from the chooser', async ({ page }) => {
  const repo = await makeRepo()
  const app = await startApp(repo, [])
  try {
    await page.goto(app.url)
    await page.getByRole('button', { name: 'Close review' }).click()
    await expect(page.locator('.decision-overlay')).toContainText('Review closed')

    expect(await app.exited).toBe(0)
    expect(resultOf(app).status).toBe('closed')
  } finally {
    stopApp(app)
  }
})

test('review uncommitted changes from the chooser', async ({ page }) => {
  const repo = await makeRepo()
  await writeFile(
    join(repo, 'a.ts'),
    'const one = 1\nconst two = 2\nconst three = 3\nconst five = 5\n',
  )
  const app = await startApp(repo, [])
  try {
    await page.goto(app.url)
    await page.getByRole('button', { name: 'Uncommitted changes' }).click()

    await expect(page.locator('.pr-header')).toContainText('main')
    await expect(page.locator('.pr-header')).toContainText('working tree')
    await expect(page.locator('.pr-commits')).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Merge pull request' })).toHaveCount(0)
    await expect(page.locator('.diff-container')).toContainText('five')

    await page
      .locator('.pr-header')
      .getByRole('button', { name: 'Close', exact: true })
      .click()
    await page.getByRole('button', { name: 'Close review' }).click()
    await expect(page.locator('.decision-overlay')).toContainText('Review closed')

    expect(await app.exited).toBe(0)
    expect(resultOf(app).status).toBe('closed')
  } finally {
    stopApp(app)
  }
})

test('review uncommitted changes with the flag', async ({ page }) => {
  const repo = await makeRepo()
  await writeFile(
    join(repo, 'a.ts'),
    'const one = 1\nconst two = 2\nconst three = 3\nconst five = 5\n',
  )
  const app = await startApp(repo, ['--uncommitted'])
  try {
    await page.goto(app.url)
    await expect(page.locator('.pr-header')).toContainText('main')
    await expect(page.locator('.pr-header')).toContainText('working tree')
    await expect(page.locator('.diff-container')).toContainText('five')

    await page
      .locator('.pr-header')
      .getByRole('button', { name: 'Close', exact: true })
      .click()
    await page.getByRole('button', { name: 'Close review' }).click()
    await expect(page.locator('.decision-overlay')).toContainText('Review closed')

    expect(await app.exited).toBe(0)
    expect(resultOf(app).status).toBe('closed')
  } finally {
    stopApp(app)
  }
})

test.describe('copy feedback', () => {
  test.use({ permissions: ['clipboard-read', 'clipboard-write'] })

  test('copy feedback keeps the review open with its comments', async ({ page }) => {
    const repo = await makeRepo()
    const app = await startApp(repo)
    try {
      await page.goto(app.url)
      const copy = page.getByRole('button', { name: 'Copy feedback' })
      await expect(copy).toBeVisible()
      await expect(copy).toBeDisabled()

      await addComment(page, 'Please rename')
      await expect(copy).toBeEnabled()
      await copy.click()
      await expect(page.locator('.toast')).toHaveText('Feedback copied')

      // The clipboard holds the file, the line, the side, and the comment.
      const text = await page.evaluate(() => navigator.clipboard.readText())
      expect(text.startsWith('## Review feedback\n\n')).toBe(true)
      expect(text).toMatch(/### a\.ts:[1-9]\d* \(additions\)\n\nPlease rename$/)

      // Copying ends nothing: the page stays and the review can still decide.
      await expect(page.locator('.decision-overlay')).toHaveCount(0)
      expect(app.proc.exitCode).toBeNull()

      const changes = page.locator('.request-changes')
      await expect(changes).toBeEnabled()
      await changes.click()
      await expect(page.locator('.decision-overlay')).toContainText('Changes requested')
      expect(await app.exited).toBe(0)
      expect(resultOf(app).comments?.[0]).toMatchObject({
        file: 'a.ts',
        side: 'additions',
        body: 'Please rename',
      })
    } finally {
      stopApp(app)
    }
  })

  test('copy feedback still answers on an empty diff', async ({ page }) => {
    const repo = await makeRepo()
    await writeFile(
      join(repo, 'a.ts'),
      'const one = 1\nconst two = 2\nconst three = 3\nconst five = 5\n',
    )
    const app = await startApp(repo, ['--uncommitted'])
    try {
      // A short poll raises the "diff changed" banner quickly.
      await page.goto(app.url.replace('#', '?poll-ms=200#'))
      await expect(page.locator('.diff-container')).toContainText('five')
      await addComment(page, 'Please rename')

      // Clean the worktree, then take the empty diff the banner offers.
      git(repo, ['checkout', '--', 'a.ts'])
      await page.getByRole('button', { name: /Refresh/ }).click()
      await expect(page.locator('.empty-diff')).toContainText('is empty')

      // The comment is still copyable here, and the toast has nowhere but the
      // empty page to show on.
      const copy = page.getByRole('button', { name: 'Copy feedback' })
      await expect(copy).toBeEnabled()
      await copy.click()
      await expect(page.locator('.toast')).toHaveText('Feedback copied')
      const text = await page.evaluate(() => navigator.clipboard.readText())
      expect(text).toContain('Please rename')
      expect(text).toMatch(/### a\.ts:\d+ \(additions\)/)

      // With no lines to hang it on, the comment is listed instead — and it can
      // still be deleted, which the header count then reflects.
      const panel = page.locator('.outdated-comments')
      await expect(panel).toContainText('Saved comments (1)')
      await expect(panel).toContainText('Please rename')
      await panel.getByRole('button', { name: 'Delete' }).click()
      await expect(panel).toHaveCount(0)
      await expect(page.locator('.request-changes')).toHaveText('Request Changes (0)')
      await expect(page.getByRole('button', { name: 'Copy feedback' })).toBeDisabled()
    } finally {
      stopApp(app)
    }
  })

  test('copy feedback reports a clipboard that refuses', async ({ page }) => {
    const repo = await makeRepo()
    const app = await startApp(repo)
    try {
      await page.goto(app.url)
      await addComment(page, 'Please rename')
      await page.evaluate(() => {
        Object.defineProperty(navigator, 'clipboard', {
          configurable: true,
          value: { writeText: () => Promise.reject(new Error('denied')) },
        })
      })
      await page.getByRole('button', { name: 'Copy feedback' }).click()
      await expect(page.locator('.toast')).toHaveText("Couldn't copy feedback")
      await expect(page.locator('.decision-overlay')).toHaveCount(0)
      expect(app.proc.exitCode).toBeNull()
    } finally {
      stopApp(app)
    }
  })
})

test('merge conflict leaves the repo clean', async ({ page }) => {
  const repo = await makeConflictRepo()
  const app = await startApp(repo)
  try {
    await page.goto(app.url)
    await page.getByRole('button', { name: 'Merge pull request' }).click()
    await expect(page.locator('.conflict-banner')).toContainText('shared.txt')

    await page.waitForTimeout(1000)
    expect(app.proc.exitCode).toBeNull()
    expect(git(repo, ['status', '--porcelain']).trim()).toBe('')
  } finally {
    stopApp(app)
  }
})
