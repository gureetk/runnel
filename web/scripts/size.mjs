// SPDX-License-Identifier: GPL-3.0-or-later
// Holds the web interface's first load to its limit (docs/02-architecture.md,
// section 9): the bytes a browser receives for the files that index.json
// lists as the first load, each as the server sends it, compressed where it
// is stored compressed. Run after `npm run build`; CI runs it.
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

export const limit = 200 * 1024

/** @type {{files: Record<string, {stored: number}>, first: string[]}} */
const index = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'internal', 'web', 'dist', 'index.json'), 'utf8'),
)
let total = 0
for (const name of index.first) {
  const f = index.files[name]
  if (!f) throw new Error(`first load names ${name}, which is not built`)
  total += f.stored
  console.log(`${String(f.stored).padStart(8)}  ${name}`)
}
console.log(`${String(total).padStart(8)}  first load, of a limit of ${limit} bytes`)
if (total > limit) {
  console.error(`The first load is ${total} bytes, over its limit of ${limit}.`)
  process.exit(1)
}
