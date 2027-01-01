// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { MediaFile } from './api.ts'
import { chips, clockTime, details, language, resolution, size, versionName, versions, range, rangeFacts } from './facts.ts'

function file(over: Partial<MediaFile> = {}): MediaFile {
  return {
    id: 1,
    label: null,
    part: 0,
    available: true,
    container: 'matroska',
    size: 2_400_000_000,
    duration_ms: 6_724_000,
    bit_rate: 2_900_000,
    video: { codec: 'h264', profile: 'High', width: 1920, height: 1080, bit_depth: 8, fps: 23.976, hdr: null },
    audio: [
      { idx: 1, codec: 'ac3', channels: 6, layout: '5.1(side)', lang: 'eng', title: null, default: true, forced: false },
      { idx: 2, codec: 'aac', channels: 2, layout: 'stereo', lang: 'jpn', title: null, default: false, forced: false },
    ],
    subtitles: [{ idx: 3, codec: 'subrip', lang: 'eng', title: 'Full', default: true, forced: false, hearing_impaired: false }],
    chapters: [{ start_ms: 0, title: null }],
    ...over,
  }
}

test('info chips in the order the pages draw them', () => {
  assert.deepEqual(chips([file()]), ['1080p', 'H.264', 'SDR', '5.1', 'Subtitles'])
  const hdr = file({ video: { codec: 'hevc', profile: 'Main 10', width: 3840, height: 1600, bit_depth: 10, fps: 24, hdr: 'hdr10' }, subtitles: [] })
  assert.deepEqual(chips([hdr]), ['4K', 'HEVC', 'HDR10', '5.1'])
  // The server's names for a range (docs/04-api.md, section 4).
  assert.deepEqual(['hdr10', 'hlg', 'dv', '', null].map(range), ['HDR10', 'HLG', 'Dolby Vision', 'SDR', 'SDR'])
  // What stands behind it, where the server says.
  const v = (over: object) => ({ ...hdr.video!, ...over })
  assert.equal(rangeFacts(v({ transfer: 'pq' })), 'HDR10 · PQ')
  assert.equal(rangeFacts(v({ transfer: 'pq', hdr10plus: true })), 'HDR10+ · PQ')
  assert.equal(rangeFacts(v({ hdr: 'dv', transfer: 'pq', dv_profile: 5, dv_compat: 0 })), 'Dolby Vision, profile 5 · PQ')
  assert.equal(rangeFacts(v({ hdr: 'dv', transfer: 'pq', dv_profile: 8, dv_compat: 1, hdr10plus: true })), 'Dolby Vision, profile 8.1 · HDR10+ · PQ')
  assert.equal(rangeFacts(v({ hdr: 'dv', transfer: 'hlg', dv_profile: 8, dv_compat: 4 })), 'Dolby Vision, profile 8.4 · HLG')
  assert.equal(rangeFacts(v({ hdr: 'hlg', transfer: 'hlg' })), 'HLG')
  assert.equal(rangeFacts(v({ hdr: null })), 'SDR')
  // A server from before the facts sends hdr alone.
  assert.equal(rangeFacts(v({})), 'HDR10')
  assert.deepEqual(chips([file({ video: v({ hdr10plus: true }), subtitles: [] })]), ['4K', 'HEVC', 'HDR10+', '5.1'])
  assert.deepEqual(chips([file(), file({ id: 2, label: "Director's cut" })]), ['1080p', 'H.264', 'SDR', '5.1', 'Subtitles', '2 versions'])
  assert.deepEqual(chips([]), [])
  // A file of audio alone has no picture chips.
  assert.deepEqual(chips([file({ video: null, subtitles: [] })]), ['5.1'])
})

test('pictures by their size', () => {
  assert.equal(resolution(1920, 800), '1080p')
  assert.equal(resolution(1280, 720), '720p')
  assert.equal(resolution(720, 576), '576p')
  assert.equal(resolution(3840, 2160), '4K')
})

test('versions and their parts', () => {
  const v = versions([file(), file({ id: 2, label: '720p', part: 1, duration_ms: 3_000_000 }), file({ id: 3, label: '720p', part: 2, duration_ms: 3_000_000 })])
  assert.equal(v.length, 2)
  assert.equal(versionName(v[0], 0), 'Version 1')
  assert.equal(versionName(v[1], 1), '720p')
  assert.equal(v[1].line, '1080p · 1 h 40 min · 2 parts')
})

test('File details', () => {
  const s = details(file())
  assert.deepEqual(
    s.map((x) => x.heading),
    ['Video', 'Audio', 'Subtitles', 'File'],
  )
  assert.deepEqual(s[0].rows, [
    ['Resolution', '1920 × 1080'],
    ['Codec', 'H.264 High, 8-bit'],
    ['Range', 'SDR'],
    ['Frame rate', '23.976 fps'],
  ])
  assert.deepEqual(s[1].rows[0], ['Track 1', 'English · Dolby Digital · 5.1 · Default'])
  assert.deepEqual(s[2].rows[0], ['Track 1', 'English · Full · SRT · Default'])
  assert.deepEqual(s[3].rows, [
    ['Container', 'Matroska'],
    ['Size', '2.4 GB'],
    ['Duration', '1:52:04'],
    ['Bit rate', '2.9 Mb/s'],
    ['Chapters', '1'],
  ])
  const away = details(file({ available: false, audio: [], subtitles: [] }))
  assert.deepEqual(away.at(-1)?.rows.at(-1), ['State', 'Away: its disk or folder cannot be reached'])
})

test('small words', () => {
  assert.equal(language('jpn'), 'Japanese')
  assert.equal(language('und'), null)
  assert.equal(language('xyz'), 'XYZ')
  assert.equal(clockTime(59_000), '0:59')
  assert.equal(size(312_276_541), '312 MB')
})
