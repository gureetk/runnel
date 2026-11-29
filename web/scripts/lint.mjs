// SPDX-License-Identifier: GPL-3.0-or-later
// Checks that TypeScript and Svelte do not: every source file starts with the
// licence line, and nothing puts text into the page as HTML
// (docs/02-architecture.md, section 10).
import { readFileSync, readdirSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const web = join(dirname(fileURLToPath(import.meta.url)), '..')
const spdx = 'SPDX-License-Identifier: GPL-3.0-or-later'
const source = /\.(svelte|ts|mjs|js|css|html)$/
const asHTML = /\{@html\b|\.innerHTML\b|\.outerHTML\b|insertAdjacentHTML|document\.write/

/** @param {string} dir @returns {string[]} */
function files(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    if (e.name === 'node_modules' || e.name === 'dist') return []
    const p = join(dir, e.name)
    return e.isDirectory() ? files(p) : source.test(e.name) ? [p] : []
  })
}

let bad = 0
for (const p of files(web)) {
  const name = relative(web, p)
  const text = readFileSync(p, 'utf8')
  if (!text.split('\n', 1)[0].includes(spdx)) {
    console.error(`${name}: the first line is not the licence line`)
    bad++
  }
  if (name !== join('scripts', 'lint.mjs') && asHTML.test(text)) {
    console.error(`${name}: puts text into the page as HTML`)
    bad++
  }
}
if (bad) process.exit(1)
