// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { duration, episodeCode, href, left, over, played, progress, recorded, sub } from './cards.ts'
import type { Card } from './api.ts'

const base: Card = { id: 1, type: 'movie', library_id: 1, title: 'Paper Comets', sort_title: 'paper comets', available: true, seq: 1 }
const ep: Card = { ...base, id: 4812, type: 'episode', title: 'The Quiet Morning', series_id: 377, series_title: 'Harbor Lantern', season: 1, episode: 5, runtime_ms: 1_440_000, state: { position_ms: 480_000, played: false, play_count: 0, last_played_at: 1, file_id: null } }

test('a card opens its item, an episode its series with the season', () => {
  assert.equal(href(base), '/item/1')
  assert.equal(href(ep), '/item/377?season=1')
  assert.equal(href({ id: 9, type: 'season', series_id: 377, season: 0 }), '/item/377?season=0')
})

test('lengths and what is left', () => {
  assert.equal(duration(52 * 60_000), '52 min')
  assert.equal(duration(71 * 60_000), '1 h 11 min')
  assert.equal(duration(120 * 60_000), '2 h')
  assert.equal(left(ep), '16 min left')
  assert.equal(left({ ...ep, state: { ...ep.state!, played: true } }), null)
  assert.equal(progress(ep), 1 / 3)
  assert.equal(progress({ ...ep, state: { ...ep.state!, position_ms: 0 } }), null)
})

test('episodes are numbered as the design writes them', () => {
  assert.equal(episodeCode(ep), 'S1 E5')
  assert.equal(episodeCode({ season: 1, episode: 5, episode_end: 6 }), 'S1 E5–6')
  assert.equal(episodeCode({ season: 1, episode: null }), 'S1')
})

test('second lines by row', () => {
  assert.equal(sub(ep, 'continue'), 'S1 E5 · 16 min left')
  assert.equal(sub({ ...base, runtime_ms: 6_240_000, state: { position_ms: 1_980_000, played: false, play_count: 0, last_played_at: 1, file_id: null } }, 'continue'), 'Film · 1 h 11 min left')
  assert.equal(sub(ep, 'next'), 'S1 E5 · The Quiet Morning')
  assert.equal(sub({ ...ep, episode: null }, 'next'), 'S1 · The Quiet Morning')
  assert.equal(sub({ ...base, type: 'series', new_episodes: 2, counts: { seasons: 2 } }, 'recent'), '2 new episodes')
  assert.equal(sub({ ...base, year: 2019 }, 'grid'), '2019')
  assert.equal(sub({ ...base, type: 'series', counts: { seasons: 1 } }, 'grid'), '1 season')
  assert.equal(sub({ ...base, year: 2014 }, 'search'), 'Film · 2014')
  assert.equal(sub({ ...base, type: 'series', counts: { seasons: 2 } }, 'search'), 'Series · 2 seasons')
  assert.equal(sub({ ...base, type: 'video', date: '2019-03-12' }, 'grid'), '12 March 2019')
  assert.equal(sub({ ...base, type: 'video', date: '2019-03-12', runtime_ms: 125_000 }, 'folder'), '12 March 2019 · 2 min')
})

test('a hero card says what is new', () => {
  assert.equal(over({ ...base, genres: ['Drama', 'Comedy', 'Family'] }), 'New film · Drama, Comedy')
  assert.equal(over({ ...base, type: 'series', new_episodes: 2, genres: ['Drama'] }), '2 new episodes · Drama')
  assert.equal(over({ ...base, type: 'video', date: '2019-03-12', genres: ['x'] }), 'New video · 12 March 2019')
  assert.equal(recorded('nonsense'), null)
})

test('the played mark', () => {
  assert.equal(played(ep), false)
  assert.equal(played({ ...base, type: 'series', counts: { episodes: 4, unplayed: 0 } }), true)
  assert.equal(played({ ...base, type: 'series', counts: { episodes: 4, unplayed: 1 } }), false)
})
