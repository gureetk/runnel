// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { Marked, Previous } from './api.ts'
import { undo } from './undo.ts'

const was = (item_id: number): Previous => ({ item_id, position_ms: 0, played: false, play_count: 0, last_played_at: null, file_id: null })

// serverThat answers PUT /items/state as a server would, and keeps what it
// was sent.
function serverThat(changed: Set<number>) {
  const sent: { url: string; method: string; body: { if_seq: number; states: Previous[] } }[] = []
  const real = globalThis.fetch
  globalThis.fetch = (async (url: string, init: { method: string; body: string }) => {
    const body = JSON.parse(init.body)
    sent.push({ url, method: init.method, body })
    const skipped = body.states.map((s: Previous) => s.item_id).filter((id: number) => changed.has(id))
    return new Response(JSON.stringify({ skipped }), { status: 200 })
  }) as unknown as typeof fetch
  return { sent, done: () => (globalThis.fetch = real) }
}

test('an Undo gives back the sequence value of the mark, and leaves what changed since', async () => {
  const s = serverThat(new Set([4812]))
  try {
    const m: Marked = { previous: [was(4811), was(4812), was(4813)], seq: 1310 }
    const r = await undo('rn_x', m)
    assert.equal(s.sent.length, 1)
    assert.equal(s.sent[0].url, '/api/v1/items/state')
    assert.equal(s.sent[0].method, 'PUT')
    assert.equal(s.sent[0].body.if_seq, 1310)
    assert.deepEqual(s.sent[0].body.states.map((p) => p.item_id), [4811, 4812, 4813])
    assert.deepEqual(r.left, [4812])
    assert.deepEqual(r.put.map((p) => p.item_id), [4811, 4813])
  } finally {
    s.done()
  }
})

test('a long Undo goes in requests of 2000, each with the same sequence value', async () => {
  const s = serverThat(new Set([2500]))
  try {
    const previous = Array.from({ length: 4500 }, (_, i) => was(i + 1))
    const r = await undo('rn_x', { previous, seq: 77 })
    assert.deepEqual(s.sent.map((x) => x.body.states.length), [2000, 2000, 500])
    assert.deepEqual(s.sent.map((x) => x.body.if_seq), [77, 77, 77])
    assert.deepEqual(r.left, [2500])
    assert.equal(r.put.length, 4499)
  } finally {
    s.done()
  }
})
