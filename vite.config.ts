/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

const apiHost = process.env['API_HOST'] || 'localhost'
const apiPort = process.env['API_PORT'] || 3742

export default defineConfig({
  plugins: [react()],
  test: {
    // Forked processes keep the tests' module state isolated.
    pool: 'forks',
    silent: 'passed-only',
    // Playwright owns e2e/.
    include: ['src/**/*.test.ts', 'shared/**/*.test.ts'],
  },
  // Relative asset URLs, so the built page works at any path that ends in `/`.
  base: './',
  build: {
    // Embedded by internal/web/embed.go.
    outDir: 'internal/web/dist',
    emptyOutDir: true,
  },
  // The highlighter worker loads languages and themes with dynamic imports.
  // The default IIFE format can't code-split, so it would inline every one
  // of them; ES module workers keep them as lazy chunks.
  worker: { format: 'es' },
  server: {
    proxy: {
      // changeOrigin off so the API sees the page's own Host, which its
      // mutation check compares with Origin.
      '/api': { target: `http://${apiHost}:${apiPort}`, changeOrigin: false },
    },
  },
})
