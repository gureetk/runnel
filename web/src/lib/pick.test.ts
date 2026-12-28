// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pickEyebrow, pickMeta, pickPlayLabel } from './pick.ts'

test('pickEyebrow names the pick, kind and at most two genres', () => {
  assert.equal(
    pickEyebrow({ type: 'movie', genres: ['Adventure', 'Drama', 'Comedy'] }, 0, 5),
    "Today's pick · Film · Adventure, Drama",
  )
  assert.equal(
    pickEyebrow({ type: 'series', genres: ['Drama'] }, 1, 5),
    'Another pick · Series · Drama',
  )
  assert.equal(pickEyebrow({ type: 'movie', genres: [] }, 0, 1), "Today's pick · Film")
  assert.equal(pickEyebrow({ type: 'series' }, 2, 4), 'Another pick · Series')
  // Wrapping back to the day's first pick restores "Today's pick".
  assert.equal(pickEyebrow({ type: 'movie', genres: ['Mystery'] }, 5, 5), "Today's pick · Film · Mystery")
})

test('pickMeta formats film and series metadata and omits missing fields', () => {
  assert.equal(
    pickMeta({ type: 'movie', year: 2019, runtime_ms: 112 * 60_000, rating: 7.8 }),
    '2019 · 1 h 52 min · ★ 7.8',
  )
  assert.equal(
    pickMeta({ type: 'series', year: 2022, counts: { seasons: 2 }, rating: 8.1 }),
    '2022 · 2 seasons · ★ 8.1',
  )
  assert.equal(
    pickMeta({ type: 'series', year: 2024, counts: { seasons: 1 } }),
    '2024 · 1 season',
  )
  assert.equal(pickMeta({ type: 'movie', year: 2020 }), '2020')
  assert.equal(pickMeta({ type: 'movie', rating: 8 }), '★ 8.0')
  assert.equal(pickMeta({ type: 'series' }), '')
})

test('pickPlayLabel chooses Resume when in progress and Play otherwise', () => {
  assert.equal(pickPlayLabel(0), 'Play')
  assert.equal(pickPlayLabel(120_000), 'Resume')
  assert.equal(pickPlayLabel(1), 'Resume')
})
