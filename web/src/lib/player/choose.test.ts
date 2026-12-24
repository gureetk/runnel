// SPDX-License-Identifier: GPL-3.0-or-later
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { chooseTrack, type Choice, type Track } from './choose.ts'

// The cases every client reads (docs/10-clients.md, section 3, rule 5).
const cases = JSON.parse(readFileSync(new URL('../../../../internal/api/testdata/track_choice.json', import.meta.url), 'utf8')).cases as {
  name: string
  kind: 'audio' | 'subtitle'
  tracks: Track[]
  choice: Choice
  want: number | null
}[]

test('the shared cases of the track rule', () => {
  assert.ok(cases.length > 10)
  for (const c of cases) assert.equal(chooseTrack(c.kind, c.tracks, c.choice), c.want, c.name)
})
