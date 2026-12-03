// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ago, how, mb, position, progress, taskLine, taskName, uptime } from './admin.ts'

test('uptime, memory, a position', () => {
  const now = 1_800_000_000_000
  assert.equal(uptime(now - 12 * 60_000, now), 'up 12 min')
  assert.equal(uptime(now - 3 * 3_600_000, now), 'up 3 h')
  assert.equal(uptime(now - 6 * 86_400_000, now), 'up 6 days')
  assert.equal(mb(25_165_824), '24')
  assert.equal(mb(19_293_798), '18.4')
  assert.equal(mb(430_000_000), '410')
  assert.equal(position(518_000), '8:38')
  assert.equal(position(3_850_000), '1:04:10')
  assert.equal(ago(now - 30_000, now), 'just now')
  assert.equal(ago(now - 120_000, now), '2 min ago')
})

test('a task as an admin reads it', () => {
  const libs = (id: number) => (id === 1 ? 'Films' : undefined)
  assert.equal(taskName({ kind: 'fetch', library_id: 1 }, libs), 'Fetch details · Films')
  assert.equal(taskName({ kind: 'import', library_id: null }, libs), 'Import from Jellyfin')
  assert.equal(taskLine({ state: 'paused', paused_by: 'playback', since: 0 }), 'Waiting while something plays')
  assert.equal(progress({ state: 'running', done: 1108, total: 1790 }), '1,108 of 1,790')
  assert.equal(progress({ state: 'paused', done: 0, total: 212 }), '212 left')
})

test('how a playback is played', () => {
  assert.deepEqual(how({ transcode: null }), { label: 'Played as it is', tone: 'ok' })
  assert.equal(how({ transcode: { state: 'streaming', v: 'hevc', depth: 10, encoder: 'hevc_vaapi', memory: 1 } }).label, 'Re-encoded · HEVC 10-bit')
})
