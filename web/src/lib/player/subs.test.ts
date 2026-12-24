// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { cuesAt, parseCues, restyle } from './subs.ts'
import { defaults, parse } from './appearance.ts'

// A converted SubRip track, as ffmpeg writes it.
const ass = `[Script Info]
PlayResX: 384
PlayResY: 288

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,16,&Hffffff,&Hffffff,&H0,&H0,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,0
Style: Sign,Arial,20,&Hffffff,&Hffffff,&H0,&H0,0,0,0,0,100,100,0,0,1,1,0,8,10,10,10,0

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:05.00,0:00:07.00,Default,,0,0,0,,{\\i1}Second{\\i0}, with a comma\\Nand a line
Dialogue: 0,0:00:01.00,0:00:06.00,Default,,0,0,0,,{\\an8}Above
Dialogue: 0,0:00:02.00,0:00:03.00,Default,,0,0,0,,{\\p1}m 0 0 l 1 1{\\p0}
`

test('the cues of a converted track', () => {
  const cues = parseCues(ass)
  assert.deepEqual(cues, [
    { start: 1, end: 6, runs: [{ text: 'Above', italic: false }], top: true },
    { start: 5, end: 7, runs: [{ text: 'Second', italic: true }, { text: ', with a comma\nand a line', italic: false }], top: false },
  ])
  assert.deepEqual(cuesAt(cues, 0), [])
  assert.deepEqual(cuesAt(cues, 5.5).map((c) => c.start), [1, 5])
  assert.deepEqual(cuesAt(cues, 6).map((c) => c.start), [5])
})

test('a styled track takes the size in every style and the lift at the bottom', () => {
  const out = restyle(ass, 1.2, 0.1)
  assert.match(out, /^Style: Default,Arial,19\.2,.*,2,10,10,39,0$/m)
  assert.match(out, /^Style: Sign,Arial,24,.*,8,10,10,10,0$/m)
  assert.equal(restyle(ass, 1, 0), ass)
})

test('what is kept of a person’s settings', () => {
  assert.deepEqual(parse(null), defaults)
  assert.deepEqual(parse('not json'), defaults)
  assert.deepEqual(parse('{"size":"huge","position":"highest","box":true,"next":false}'), { size: 'default', position: 'highest', box: true, next: false })
})
