// SPDX-License-Identifier: GPL-3.0-or-later
// The review pane does nothing about a film or a series before it has read
// the match that it has (docs/18-web-interface.md, section 5). The
// component is compiled by Vite, as the build does, and rendered to text.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer, type ViteDevServer } from 'vite'

let vite: ViteDevServer
before(async () => {
  // What the modules read of the page as they load.
  Object.assign(globalThis, {
    addEventListener: () => {},
    location: new URL('http://runnel.invalid/server/review/7'),
    history: { state: null, replaceState: () => {}, pushState: () => {} },
    document: { addEventListener: () => {} },
    localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
  })
  vite = await createServer({
    root: new URL('../../..', import.meta.url).pathname,
    appType: 'custom',
    logLevel: 'error',
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  })
})
after(() => vite.close())

const byHand = {
  match: { state: 'manual', confidence: null },
  title: 'Salt Road',
  year: 2010,
  poster: null,
  provider: 'tmdb',
  value: '700',
  season_offset: 1,
  episode_offset: 12,
  numbering: 'absolute',
  anime_lists: null,
}

test('nothing can be done about a title before its match is read', async () => {
  const { default: ReviewItem } = await vite.ssrLoadModule('/src/pages/admin/ReviewItem.svelte')
  const { render } = await vite.ssrLoadModule('svelte/server')
  const shown = (type: string, why: object) =>
    render(ReviewItem, {
      props: {
        item: { id: 7, type, library_id: 1, library: 'Shows', title: 'Salt Road', year: 2010, path: '/m/Salt Road', state: 'review', confidence: null, why },
        token: 't',
        onmatched: () => {},
      },
    }).body as string
  for (const [type, why] of [
    ['series', { reason: 'unmapped', files: 2 }],
    ['movie', { reason: 'stray', stray: true }],
    ['series', { reason: 'too_close', candidates: 2, best: 0.9, second: 0.9 }],
  ] as const) {
    const html = shown(type, why)
    assert.match(html, /Reading the match it has/, type)
    assert.doesNotMatch(html, /<button/, `${type}, ${why.reason}`)
  }
  // An episode has no match to read.
  assert.match(shown('episode', { reason: 'unnumbered' }), /Leave it as it is/)
})

test('a match that could not be read says so, and is read again', async () => {
  const { MatchRead } = await vite.ssrLoadModule('/src/lib/matchread.svelte.ts')
  const fetched = globalThis.fetch
  try {
    globalThis.fetch = (() => Promise.reject(new TypeError('offline'))) as typeof fetch
    const m = new MatchRead('t', 7)
    await m.read()
    assert.equal(m.now, null)
    assert.equal(m.problem, "Can't reach the server. Try again.")
    globalThis.fetch = (() => Promise.resolve(Response.json(byHand))) as typeof fetch
    await m.read()
    assert.equal(m.problem, '')
    assert.deepEqual(m.now, byHand)
  } finally {
    globalThis.fetch = fetched
  }
})
