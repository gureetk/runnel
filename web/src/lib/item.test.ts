// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { Card, Detail } from './api.ts'
import { ask, canChange, canMatch, collectionLine, earlier, episodeLine, episodeTitle, facts, mainAction, meta, noDetails, people, role, seasonChip } from './item.ts'

const film: Detail = {
  id: 5031,
  type: 'movie',
  library_id: 1,
  title: 'Paper Comets',
  sort_title: 'paper comets',
  year: 2019,
  runtime_ms: 6_720_000,
  content_rating: '12',
  rating: 7.4,
  genres: ['Drama', 'Adventure'],
  available: true,
  state: { position_ms: 2_460_000, played: false, play_count: 0, last_played_at: null, file_id: null },
  added_at: Date.UTC(2026, 2, 3, 12),
  original_title: 'Papirkometer',
  credits: {
    cast: [{ person_id: 1, name: 'Ada Ostrova', role: 'Ida' }],
    crew: [
      { person_id: 3, name: 'Wim Pellerin', role: 'Screenplay', department: 'Writing' },
      { person_id: 2, name: 'Lise Varn', role: 'Director', department: 'Directing' },
    ],
  },
  seq: 1,
}

test('the main action says what would happen', () => {
  assert.equal(mainAction(film), 'Resume · 1 h 11 min left')
  assert.equal(mainAction({ ...film, state: { ...film.state!, position_ms: 0 } }), 'Play')
  assert.equal(mainAction({ ...film, available: false }), 'Not available')
  const series: Detail = {
    id: 377,
    type: 'series',
    library_id: 2,
    title: 'Harbor Lantern',
    sort_title: 'harbor lantern',
    available: true,
    counts: { episodes: 24, unplayed: 20, seasons: 2 },
    resume: { id: 4812, season: 1, episode: 5, position_ms: 512_000 },
    seq: 1,
  }
  assert.equal(mainAction(series, { runtime_ms: 1_440_000, state: { position_ms: 512_000, played: false, play_count: 0, last_played_at: null, file_id: null } }), 'Resume S1 E5 · 15 min left')
  assert.equal(mainAction({ ...series, resume: { id: 4813, season: 1, episode: 6, position_ms: 0 } }), 'Play S1 E6')
  assert.equal(mainAction({ ...series, resume: { id: 4813, season: 1, episode: null, position_ms: 0 } }), 'Play S1')
  assert.equal(mainAction({ ...series, counts: { episodes: 24, unplayed: 0, seasons: 2 } }), 'Play from start')
  const items: Card[] = [{ id: 1, type: 'movie', library_id: 1, title: 'Paper Comets', sort_title: 'paper comets', year: 2019, available: true, seq: 1 }]
  assert.equal(mainAction({ id: 9, type: 'collection', library_id: 1, title: 'C', sort_title: 'c', available: true, items, resume: { id: 1, position_ms: 9 }, seq: 1 }), 'Resume Paper Comets')
})

test('meta lines and facts', () => {
  assert.deepEqual(meta(film), ['2019', '1 h 52 min', '12'])
  assert.deepEqual(meta({ ...film, type: 'video', date: '2019-03-12', runtime_ms: 125_000 }), ['12 March 2019', '2 min'])
  assert.deepEqual(facts(film), [
    ['Genres', 'Drama, Adventure'],
    ['Director', 'Lise Varn'],
    ['Writer', 'Wim Pellerin'],
    ['Original title', 'Papirkometer'],
    ['Added', '3 March 2026'],
  ])
  const series: Detail = {
    ...film,
    type: 'series',
    counts: { episodes: 24, unplayed: 3, seasons: 2 },
    original_title: null,
    credits: { cast: [], crew: [{ person_id: 4, name: 'Hal Moen', role: 'Creator', department: 'Writing' }] },
  }
  assert.deepEqual(facts(series), [
    ['Genres', 'Drama, Adventure'],
    ['Created by', 'Hal Moen'],
    ['Seasons', '2 · 24 episodes'],
    ['Unwatched', '3'],
  ])
})

test('long lists of crew are cut short', () => {
  const crew = [1, 2, 3, 4, 5].map((i) => ({ person_id: i, name: `W${i}`, role: 'Writer', department: 'Writing' }))
  assert.deepEqual(facts({ ...film, original_title: null, added_at: undefined, credits: { cast: [], crew } }), [
    ['Genres', 'Drama, Adventure'],
    ['Writers', 'W1, W2, W3 and 2 more'],
  ])
})

test('cast, then directing, then writing', () => {
  assert.deepEqual(
    people(film).map((p) => p.name),
    ['Ada Ostrova', 'Lise Varn', 'Wim Pellerin'],
  )
  assert.equal(role({ person_id: 1, name: 'x', role: 'Edda', episodes: 12 }), 'Edda · 12 episodes')
})

test('episodes', () => {
  const e: Card = {
    id: 4812,
    type: 'episode',
    library_id: 2,
    title: 'The Quiet Morning',
    sort_title: 'quiet morning',
    season: 1,
    episode: 5,
    date: '2021-04-12',
    runtime_ms: 1_440_000,
    available: true,
    state: { position_ms: 480_000, played: false, play_count: 0, last_played_at: null, file_id: null },
    seq: 1,
  }
  assert.equal(episodeTitle(e), '5. The Quiet Morning')
  assert.equal(episodeTitle({ ...e, episode_end: 6 }), '5–6. The Quiet Morning')
  assert.equal(episodeTitle({ ...e, episode: null, title: 'The Lighthouse' }), 'The Lighthouse')
  assert.equal(episodeLine(e), '24 min · 12 Apr 2021 · 16 min left')
  const list = [1, 2, 3, 4].map((id) => ({ ...e, id, state: { ...e.state!, played: id === 2 } }))
  assert.deepEqual(earlier(list, 4), [1, 3])
  assert.deepEqual(earlier(list, 1), [])
  assert.equal(seasonChip({ season: 2, title: 'Season 2', counts: { episodes: 12, unplayed: 3 } }, false), 'Season 2 · 3 unwatched')
  assert.equal(seasonChip({ season: 2, title: 'Season 2', counts: { episodes: 12, unplayed: 12 } }, false), 'Season 2')
  assert.equal(seasonChip({ season: 0, title: '', counts: { episodes: 2, unplayed: 1 } }, true), 'Specials')
})

test('collections and questions', () => {
  const f = (id: number, year: number, position_ms = 0): Card => ({
    id,
    type: 'movie',
    library_id: 1,
    title: 'F',
    sort_title: 'f',
    year,
    available: true,
    state: { position_ms, played: false, play_count: 0, last_played_at: null, file_id: null },
    seq: 1,
  })
  assert.deepEqual(collectionLine({ items: [f(1, 2019, 5), f(2, 2023)] }), ['2 films', '2019–2023', '1 in progress'])
  assert.deepEqual(ask({ type: 'series', title: 'Harbor Lantern', n: 24 }, true), {
    title: 'Mark the whole series as played?',
    body: 'All 24 episodes of Harbor Lantern will be marked as played, and their progress cleared.',
    yes: 'Mark as played',
  })
  assert.equal(ask({ type: 'collection', title: 'Paper Comets Collection', n: 2 }, false).body, 'Both films of Paper Comets Collection will be marked as unplayed, and their progress cleared.')
})

test('a film or a series without details is offered a match', () => {
  const bare = { type: 'series' as const, images: undefined, match: { state: 'unmatched' as const } }
  assert.equal(noDetails(bare), true)
  assert.equal(noDetails({ ...bare, type: 'movie' }), true)
  assert.equal(noDetails({ ...bare, type: 'video' }), false)
  assert.equal(noDetails({ ...bare, match: { state: 'ignored' } }), true)
  assert.equal(noDetails({ ...bare, match: { state: 'manual' } }), false)
  assert.equal(noDetails({ ...bare, images: { poster: {} as never } }), false)
  for (const state of ['unmatched', 'review', 'ignored'] as const) assert.equal(canMatch({ match: { state } }), true, state)
  assert.equal(canMatch({ match: { state: 'matched' } }), false)
  assert.equal(canMatch({ match: undefined }), false)
  for (const state of ['unmatched', 'review', 'ignored'] as const) assert.equal(canChange({ type: 'movie', match: { state } }), false, state)
  for (const state of ['matched', 'manual'] as const) assert.equal(canChange({ type: 'movie', match: { state } }), true, state)
  // Before the detail comes: a card with artwork has a match, most likely.
  assert.equal(canChange({ type: 'movie', images: { poster: { key: 'k', w: [342], ar: 0.67, color: null } } }), true)
  assert.equal(canChange({ type: 'movie' }), false)
})
