// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { ProgressReport } from '../api.ts'
import { Reporter, type Now } from './report.ts'

function setup() {
  const sent: (ProgressReport & { keepalive: boolean })[] = []
  let at = 0
  let pos = 0
  const now = (): Now => ({ item_id: 7, file_id: 9, position_ms: pos, mode: 'remux', audio_idx: 1, sub_idx: null, dropped_frames: 2, warmed: false })
  const r = new Reporter('s', now, async (b, keepalive) => void sent.push({ ...b, keepalive }), () => at)
  return { r, sent, at: (ms: number, p = ms) => ((at = ms), (pos = p)) }
}

test('nothing is reported before the playback has begun', () => {
  const { r, sent } = setup()
  r.change(true)
  r.tick(false)
  r.stop()
  assert.equal(sent.length, 0)
})

test('reports are numbered, and go every 10 seconds, at once on a change and at the stop', () => {
  const { r, sent, at } = setup()
  at(0, 60_000.4)
  r.begin({ pressed_to_playing_ms: 300 })
  r.begin({})
  at(9_999, 70_000)
  r.tick(false)
  at(10_000, 70_000)
  r.tick(false)
  at(30_000, 90_000)
  r.tick(true)
  r.change(true)
  at(31_000, 90_000)
  r.stop(true)
  r.stop()
  r.change(false)
  assert.deepEqual(sent.map((s) => [s.seq, s.state, s.position_ms, s.keepalive]), [[1, 'playing', 60_000, false], [2, 'playing', 70_000, false], [3, 'paused', 90_000, false], [4, 'stopped', 90_000, true]])
  assert.deepEqual(sent[0].timings, { pressed_to_playing_ms: 300 })
  assert.deepEqual(sent[0].stats, { decoder: 'browser', dropped_frames: 2, warmed: false })
  assert.equal(sent[1].stats, undefined)
  assert.deepEqual(sent[3].stats, sent[0].stats)
})
