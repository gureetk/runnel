// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { audioPlan, decodes, videoPlan } from './plan.ts'

const only = (...codecs: string[]) => (t: string) => codecs.some((c) => t.includes(`codecs="${c}"`))
const video = (mp4: string | null, more: object = {}) => ({ codec: 'hevc', profile: 'Main 10', width: 3840, height: 2160, bit_depth: 10, fps: 24, hdr: null, mp4_codecs: mp4, ...more })
const track = (mp4: string | null) => ({ idx: 1, codec: 'ac3', lang: null, title: null, default: true, forced: false, channels: 6, layout: '5.1', mp4_codecs: mp4 })

test('video is copied where the browser decodes it, and else re-encoded', () => {
  assert.deepEqual(videoPlan(video('hvc1.2.4.L150.90'), only('hvc1.2.4.L150.90'), ['h264']), { v: 'copy' })
  assert.deepEqual(videoPlan(video('hvc1.2.4.L150.90'), only('avc1.640028'), ['hevc', 'h264']), { v: 'h264', max_h: 1080 })
  assert.deepEqual(videoPlan(video(null, { height: 720 }), only('vp09.00.40.08'), ['h264', 'vp9']), { v: 'vp9', depth: 8 })
  assert.deepEqual(videoPlan(video(null, { height: 720 }), only('vp09.00.40.08', 'vp09.02.40.10'), ['vp9']), { v: 'vp9' })
  assert.equal(videoPlan(video('hvc1.2.4.L150.90'), only('hvc1.2.4.L150.90'), [], new Set(['copy'])), null)
  assert.deepEqual(videoPlan(video('avc1.640028', { bit_depth: 8, height: 1080 }), only('avc1.640028'), ['h264'], new Set(['copy'])), { v: 'h264' })
})

test('audio is copied where the browser decodes it, and else AAC', () => {
  assert.equal(audioPlan(track('ac-3'), only('ac-3')), 'copy')
  assert.equal(audioPlan(track('ac-3'), only('mp4a.40.2')), 'aac')
  assert.equal(audioPlan(track(null), only('mp4a.40.2')), 'aac')
  assert.equal(audioPlan(track('ac-3'), only('ac-3'), new Set(['copy'])), 'aac')
  assert.equal(audioPlan(track(null), only(), new Set(['aac'])), null)
  // Opus is asked about by both its names.
  assert.equal(decodes(only('Opus'), 'audio', 'opus'), true)
})
