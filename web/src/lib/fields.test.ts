// SPDX-License-Identifier: GPL-3.0-or-later
// The API's answers are typed by hand in api.ts and admin.ts, and nothing
// else holds those names to the server's: a page that asks for a name the
// server does not send shows nothing, and no type check can tell. So every
// name in them is one the documents give: docs/04-api.md, and section 7 of
// docs/06-library-and-metadata.md for an import's request. The Go tests
// hold the server to the same documents.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')

const documents = read('../../../docs/04-api.md') + read('../../../docs/06-library-and-metadata.md')

// A name is given as a key of an example, "name":, between backticks, or
// as a parameter of an address.
const given = new Set(
  [/"([a-z][a-z0-9_]*)"\s*:/g, /`([a-z][a-z0-9_]*)`/g, /[?&]([a-z][a-z0-9_]*)=/g].flatMap((re) => [...documents.matchAll(re)].map((m) => m[1])),
)

// fields lists the names that the interfaces of a source file declare,
// those of the objects written inside them among them.
function fields(source: string): { in: string; name: string }[] {
  const code = source.replace(/\/\/.*$/gm, '')
  const out: { in: string; name: string }[] = []
  for (const head of code.matchAll(/interface\s+(\w+)[^{]*\{/g)) {
    const from = head.index + head[0].length
    let depth = 1
    let to = from
    for (; depth > 0 && to < code.length; to++) depth += code[to] === '{' ? 1 : code[to] === '}' ? -1 : 0
    for (const m of code.slice(from - 1, to).matchAll(/(?<=[{;,\n]\s*)([A-Za-z_]\w*)\??:/g)) out.push({ in: head[1], name: m[1] })
  }
  return out
}

test('every name in an answer the web interface types is one the documents give', () => {
  const all = [...fields(read('./api.ts')), ...fields(read('./admin.ts'))]
  assert.ok(all.length > 400, `only ${all.length} names were found, so the interfaces are not read any more`)
  assert.deepEqual(
    all.filter((f) => !given.has(f.name)).map((f) => `${f.in}.${f.name}`),
    [],
  )
})
