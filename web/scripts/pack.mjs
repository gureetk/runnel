// SPDX-License-Identifier: GPL-3.0-or-later
// After `vite build`: writes the built web interface into internal/web/dist,
// which the server embeds (docs/02-architecture.md, sections 9 and 12).
//
// - Text files are stored compressed with gzip, at its highest level; the
//   server sends them as they are to a browser that takes gzip.
// - Fonts and pictures are stored as they are: they are compressed already.
// - index.json lists every file with its type of storage and its ETag, and
//   the files of the first load, which scripts/size.mjs holds to its limit.
// - licences.txt carries the licences of what Runnel ships besides its own
//   code: in the page, Svelte's runtime, the Figtree typeface, and the
//   subtitle renderer jassub with what its engine is built from
//   (subtitle-licences.txt); in the server, what server-licences.txt holds
//   (the SQLite driver, SQLite, and Go's own), which
//   internal/web/licences_test.go holds to go.mod.
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync, constants } from 'node:zlib'

const web = join(dirname(fileURLToPath(import.meta.url)), '..')
const built = join(web, 'dist')
const out = join(web, '..', 'internal', 'web', 'dist')
const keep = 'README.md' // the one file of out/ in the repository

const compressible = new Set(['.html', '.js', '.css', '.svg', '.json', '.webmanifest', '.txt', '.wasm'])

/** @param {string} dir @returns {string[]} */
function files(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name)
    return e.isDirectory() ? files(p) : [p]
  })
}

/** @param {string} name */
function ext(name) {
  const i = name.lastIndexOf('.')
  return i < 0 ? '' : name.slice(i)
}

/** @param {string} webDir */
export function licences(webDir) {
  const svelte = readFileSync(join(webDir, 'node_modules', 'svelte', 'LICENSE.md'), 'utf8').trim()
  const version = JSON.parse(readFileSync(join(webDir, 'node_modules', 'svelte', 'package.json'), 'utf8')).version
  const ofl = readFileSync(join(webDir, 'src', 'fonts', 'OFL.txt'), 'utf8').trim()
  const jassub = readFileSync(join(webDir, 'node_modules', 'jassub', 'LICENSE'), 'utf8').trim()
  const jassubVersion = JSON.parse(readFileSync(join(webDir, 'node_modules', 'jassub', 'package.json'), 'utf8')).version
  const engine = readFileSync(join(webDir, 'scripts', 'subtitle-licences.txt'), 'utf8').trim()
  const server = readFileSync(join(webDir, 'scripts', 'server-licences.txt'), 'utf8').trim()
  return [
    'Runnel is free software under the GNU General Public License, version 3 or later.',
    'Its source code: https://github.com/gureetk/runnel',
    '',
    'Runnel also ships the following, under their own licences.',
    '',
    `== Svelte ${version} (its runtime, compiled into the page's script)`,
    '',
    svelte,
    '',
    '== Figtree (the typeface)',
    '',
    ofl,
    '',
    `== JASSUB ${jassubVersion} (the renderer of styled subtitles)`,
    '',
    'Its engine is compiled from libass, FreeType, HarfBuzz, FriBidi and Brotli. The source of the',
    `engine, with the sources it is built from: https://github.com/ThaUnknown/jassub and the npm package`,
    `jassub ${jassubVersion}. Its page script also includes rvfc-polyfill, under the GNU General Public`,
    "License, version 3, which is Runnel's own licence.",
    '',
    jassub,
    '',
    engine,
    '',
    server,
    '',
  ].join('\n')
}

function main() {
  if (!existsSync(join(built, 'index.html'))) throw new Error('web/dist/index.html is missing: run vite build first')
  writeFileSync(join(built, 'licences.txt'), licences(web))

  mkdirSync(out, { recursive: true })
  for (const name of readdirSync(out)) if (name !== keep) rmSync(join(out, name), { recursive: true, force: true })

  /** @type {Record<string, {file: string, css?: string[], imports?: string[]}>} */
  const manifest = JSON.parse(readFileSync(join(built, '.vite', 'manifest.json'), 'utf8'))
  /** @type {{files: Record<string, {gzip: boolean, etag: string, size: number, stored: number}>, first: string[]}} */
  const index = { files: {}, first: [] }
  for (const p of files(built)) {
    const name = relative(built, p).split(sep).join('/')
    if (name.startsWith('.vite/')) continue
    const data = readFileSync(p)
    const etag = createHash('sha256').update(data).digest('hex').slice(0, 32)
    const gzip = compressible.has(ext(name))
    const stored = gzip ? gzipSync(data, { level: constants.Z_BEST_COMPRESSION }) : data
    const target = join(out, gzip ? name + '.gz' : name)
    mkdirSync(dirname(target), { recursive: true })
    writeFileSync(target, stored)
    index.files[name] = { gzip, etag, size: data.length, stored: stored.length }
  }

  // The first load: the page, its entry script with every script that script
  // imports at once, their styles, the Latin files of the three weights the
  // first page draws in, the favicon and the lockup on the sign-in page.
  const first = new Set(['index.html'])
  /** @param {string} key */
  const visit = (key) => {
    const chunk = manifest[key]
    if (!chunk) return
    first.add(chunk.file)
    for (const c of chunk.css ?? []) first.add(c)
    for (const i of chunk.imports ?? []) visit(i)
  }
  visit('index.html')
  for (const name of Object.keys(index.files)) {
    if (/^assets\/figtree-latin-(400|500|600)-normal-[^/]+\.woff2$/.test(name)) first.add(name)
    if (/^assets\/runnel-lockup-lagoon-[^/]+\.svg$/.test(name)) first.add(name)
  }
  first.add('favicon.svg')
  index.first = [...first].sort()
  writeFileSync(join(out, 'index.json'), JSON.stringify(index, null, 1) + '\n')

  const total = Object.values(index.files).reduce((n, f) => n + f.stored, 0)
  console.log(`packed ${Object.keys(index.files).length} files into ${relative(web, out)}: ${(total / 1024).toFixed(1)} KiB stored`)
}

if (process.argv[1] === fileURLToPath(import.meta.url)) main()
