// SPDX-License-Identifier: GPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { chooseTrack, resolveAudio, resolveSubtitle, type Choice, type Level, type Track } from './choose.ts'

// The cases every client reads (docs/10-clients.md, section 3, rule 5).
const { cases, levels } = JSON.parse(readFileSync(new URL('../../../../internal/api/testdata/track_choice.json', import.meta.url), 'utf8')) as {
  cases: { name: string; kind: 'audio' | 'subtitle'; tracks: Track[]; choice: Choice; want: number | null }[]
  levels: { name: string; audio: Track[]; subtitles: Track[]; levels: Level[]; want_audio: number | null; want_subtitle: number | null }[]
}

test('the shared cases of the track rule', () => {
  assert.ok(cases.length > 10)
  for (const c of cases) assert.equal(chooseTrack(c.kind, c.tracks, c.choice), c.want, c.name)
})

test('the shared cases of the levels of a choice', () => {
  assert.ok(levels.length > 30)
  for (const c of levels) {
    const audio = resolveAudio(c.levels, c.audio)
    assert.equal(audio, c.want_audio, `${c.name}: audio`)
    assert.equal(resolveSubtitle(c.levels, c.subtitles, c.audio, audio), c.want_subtitle, `${c.name}: subtitles`)
  }
})

test('a way of showing subtitles that a newer server has shows none', () => {
  const later = { audio_lang: null, sub_lang: 'eng', sub_mode: 'sometimes' } as unknown as Level
  assert.equal(resolveSubtitle([later, { audio_lang: null, sub_lang: 'eng', sub_mode: 'on' }], [{ lang: 'eng' }], [], null), null)
})
