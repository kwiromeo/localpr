/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

import { Agentation } from 'agentation'
import { createRoot } from 'react-dom/client'
import './styles.css'
import { App } from './App.tsx'

// Agentation is the visual annotation overlay for UI work.
// `import.meta.env.DEV` is false in the embedded build, so the element and its
// import drop out of the page the Go server ships.
createRoot(document.getElementById('root')!).render(
  <>
    <App />
    {import.meta.env.DEV ? <Agentation /> : null}
  </>,
)
