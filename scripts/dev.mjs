/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

// The dev loop: the Go server owns the review state and every /api route, Vite
// serves the page with hot reload and proxies /api to that server (see
// vite.config.ts). The server mints a new token on each run and prints it in
// the fragment of its own URL, so this script hands the token to Vite's URL.
// Without it the page answers "No valid access token" after every restart.

import { spawn } from 'node:child_process'
import process from 'node:process'

const apiAddr = process.env['API_ADDR'] ?? '127.0.0.1:3742'
const [apiHost = 'localhost', apiPort = '3742'] = apiAddr.split(':')
const webPort = process.env['WEB_PORT'] ?? '5173'

/** Children in start order. Each leads its own process group. */
const children = []
let stopping = false

function stop(code) {
  if (stopping) return
  stopping = true
  for (const child of children) {
    if (child.pid === undefined) continue
    try {
      // The group, not just the leader: `go run` execs the real server below
      // it.
      process.kill(-child.pid, 'SIGTERM')
    } catch {
      // Already gone.
    }
  }
  process.exit(code)
}

function start(command, args, env) {
  const child = spawn(command, args, {
    detached: true,
    env: { ...process.env, ...env },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  child.stdout.pipe(process.stdout)
  child.stderr.pipe(process.stderr)
  child.on('exit', (code, signal) => stop(code ?? (signal ? 1 : 0)))
  children.push(child)
  return child
}

process.on('SIGINT', () => stop(0))
process.on('SIGTERM', () => stop(0))

start(
  process.execPath,
  ['node_modules/vite/bin/vite.js', '--port', webPort, '--strictPort'],
  { API_HOST: apiHost, API_PORT: apiPort },
)

const api = start('go', [
  'run',
  './cmd/localpr',
  '--repo',
  '.',
  '--addr',
  apiAddr,
  '--open=false',
])

let announced = false
api.stdout.setEncoding('utf8')
let buffered = ''
api.stdout.on('data', (chunk) => {
  buffered += chunk
  let end = buffered.indexOf('\n')
  while (end !== -1) {
    // Already piped to stdout; only the URL needs parsing.
    const token = /#token=(\S+)/.exec(buffered.slice(0, end))?.[1]
    buffered = buffered.slice(end + 1)
    if (token && !announced) {
      announced = true
      process.stdout.write(`\n  page  http://localhost:${webPort}/#token=${token}\n\n`)
    }
    end = buffered.indexOf('\n')
  }
})
