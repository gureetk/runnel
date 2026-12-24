// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { Detail, MediaFile, Prefs } from '../api.ts'
import { drawable, locate, pickAudio, pickSubtitle, picturesOnly, startAt, subKind, withAudio, withSubtitle } from './pick.ts'
import { versions } from '../facts.ts'

const stream = { lang: null, title: null, default: false, forced: false, external_id: null }
const audio = (idx: number, lang: string | null, more: object = {}) => ({ ...stream, idx, codec: 'aac', lang, channels: 2, layout: 'stereo', mp4_codecs: 'mp4a.40.2', in_transcode: true, ...more })
const sub = (idx: number | null, codec: string | null, lang: string | null, more: object = {}) => ({ ...stream, idx, codec, lang, hearing_impaired: false, ...more })
const file = (id: number, more: Partial<MediaFile> = {}): MediaFile => ({
  id,
  label: null,
  part: 0,
  available: true,
  container: 'matroska',
  size: 1,
  duration_ms: 600_000,
  bit_rate: null,
  video: null,
  audio: [],
  subtitles: [],
  ...more,
})
const item = (files: MediaFile[], more: Partial<Detail> = {}): Detail => ({ id: 1, type: 'movie', library_id: 1, title: 'A film', sort_title: 'a film', available: true, seq: 1, files, ...more })
const state = (position_ms: number, file_id: number) => ({ position_ms, played: false, play_count: 0, last_played_at: 1, file_id })
const prefs = (more: Partial<Prefs> = {}): Prefs => ({ audio_lang: null, sub_lang: null, sub_mode: 'off', ...more })

test('a playback starts where it was left, in the version it played', () => {
  const d = item([file(1), file(2, { label: '720p' })], { state: state(90_000, 2) })
  const s = startAt(d)
  assert.equal(s?.version.files[0].id, 2)
  assert.equal(s?.atMs, 90_000)
  assert.equal(startAt(d, { fromStart: true })?.atMs, 0)
  assert.equal(startAt(d, { fileId: 1 })?.version.files[0].id, 1)
})

test('an item in parts is located across them', () => {
  const v = versions([file(1, { part: 1 }), file(2, { part: 2 })])[0]
  assert.deepEqual(locate(v, 700_000), { part: 1, atMs: 100_000 })
  assert.deepEqual(locate(v, 1_200_000), { part: 0, atMs: 0 })
  const d = item(v.files, { state: state(700_000, 2) })
  assert.deepEqual([startAt(d)?.part, startAt(d)?.atMs], [1, 100_000])
})

test('a file that is away is passed over for one that is there', () => {
  const d = item([file(1, { available: false }), file(2, { label: '720p' })], { play: { file_id: 1, codec: null, profile: null, bit_depth: null, hdr: null, versions: 2 } })
  assert.equal(startAt(d)?.version.files[0].id, 2)
  assert.equal(startAt(item([])), null)
})

test('the audio track: the choice, or the file’s default without its commentary', () => {
  const f = file(1, { audio: [audio(1, 'eng', { comment: true, default: true }), audio(2, 'jpn'), audio(3, 'eng'), { ...audio(0, 'fre'), idx: null }] })
  assert.equal(pickAudio(f, undefined)?.idx, 2)
  assert.equal(pickAudio(f, prefs({ audio_lang: 'eng' }))?.idx, 3)
  assert.equal(pickAudio(f, prefs({ audio_lang: 'ger' }))?.idx, 2)
  assert.equal(pickAudio(file(2), undefined), null)
})

test('subtitles follow the mode', () => {
  const tracks = [sub(3, 'subrip', 'eng', { forced: true }), sub(4, 'ass', 'eng'), sub(5, 'hdmv_pgs_subtitle', 'eng')]
  const f = file(1, { audio: [audio(1, 'jpn', { default: true }), audio(2, 'eng')], subtitles: tracks })
  const jpn = f.audio[0]
  const eng = f.audio[1]
  const on = (p: Prefs, a = jpn) => pickSubtitle(f, p, a)?.idx ?? null
  assert.equal(on(prefs({ sub_mode: 'off', sub_lang: 'eng' })), null)
  assert.equal(on(prefs({ sub_mode: 'on', sub_lang: 'eng' })), 4)
  assert.equal(on(prefs({ sub_mode: 'forced', sub_lang: 'eng' })), 3)
  assert.equal(on(prefs({ sub_mode: 'auto', sub_lang: 'eng', audio_lang: 'eng' })), 4)
  assert.equal(on(prefs({ sub_mode: 'auto', sub_lang: 'eng', audio_lang: 'eng' }), eng), null)
  // With no audio language, "another language" is another track than the default.
  assert.equal(on(prefs({ sub_mode: 'auto', sub_lang: 'eng' })), null)
  assert.equal(on(prefs({ sub_mode: 'auto', sub_lang: 'eng' }), eng), 4)
})

test('pictures are not drawn, and a file with only pictures says so', () => {
  assert.equal(subKind({ codec: 'mov_text' }), 'plain')
  assert.equal(subKind({ codec: 'ssa' }), 'styled')
  assert.equal(subKind({ codec: null }), 'picture')
  const f = file(1, { subtitles: [sub(3, 'hdmv_pgs_subtitle', 'eng'), sub(null, null, 'eng', { external_id: 'a' })] })
  assert.deepEqual(drawable(f), [])
  assert.equal(picturesOnly(f), true)
  assert.equal(picturesOnly(file(2)), false)
})

test('a picked track is stored with what it looked like', () => {
  const now = prefs({ audio_lang: 'jpn', sub_mode: 'auto', sub_lang: 'eng' })
  assert.deepEqual(withAudio(now, audio(2, 'eng', { title: 'Dub' })), { audio_lang: 'eng', audio_title: 'Dub', audio_channels: 2, sub_lang: 'eng', sub_title: null, sub_forced: null, sub_mode: 'auto' })
  assert.equal(withAudio(now, audio(2, 'eng', { comment: true })), null)
  assert.equal(withSubtitle(now, 'off')?.sub_mode, 'off')
  const s = withSubtitle(now, sub(4, 'ass', 'ger', { title: 'x'.repeat(201) }))
  assert.deepEqual([s?.sub_mode, s?.sub_lang, s?.sub_title, s?.sub_forced, s?.audio_lang], ['on', 'ger', null, false, 'jpn'])
})
