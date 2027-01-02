// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { Card, HomePick } from './api.ts'
import { askPicks, clearRememberedPick, pickLine, rememberedPick, rememberPick } from './pick.ts'

const today = '2026-12-28'
const tomorrow = '2026-12-29'

// server answers as GET /home/pick does for a list of eligible ids, and keeps
// what it was asked. dayOf gives the day of the nth call, and fails names the
// calls that fail.
function server(ids: number[], dayOf: (call: number) => string = () => today, fails: number[] = []) {
  const asked: number[] = []
  const ask = async (skip: number): Promise<HomePick> => {
    const call = asked.push(skip) - 1
    if (fails.includes(call)) throw new Error('no answer')
    const item = { id: ids[skip % ids.length], type: 'movie', title: `Film ${ids[skip % ids.length]}` } as Card
    return { day: dayOf(call), count: ids.length, pick: ids.length ? { item, play_item: item.id, play_position_ms: 0 } : null }
  }
  return { ask, asked }
}

const ids = (p: { cards: Card[] } | null) => p?.cards.map((c) => c.id)

test('askPicks asks for three from skip on, before any has answered, and keeps their order', async () => {
  const waiting: { skip: number; answer: (p: HomePick) => void }[] = []
  const got = askPicks((skip) => new Promise((answer) => waiting.push({ skip, answer })), 6, today)
  assert.deepEqual(waiting.map((w) => w.skip), [6, 7, 8])
  // The last to be asked answers first.
  for (const w of waiting.reverse()) {
    w.answer({ day: today, count: 20, pick: { item: { id: 100 + w.skip, type: 'movie', title: 'A film' } as Card, play_item: 1, play_position_ms: 0 } })
  }
  const p = await got
  assert.deepEqual(ids(p), [106, 107, 108])
  assert.deepEqual([p?.day, p?.count, p?.skip], [today, 20, 6])
})

test('askPicks draws a repeated item once', async () => {
  assert.deepEqual(ids(await askPicks(server([]).ask, 0, '')), [])
  assert.deepEqual(ids(await askPicks(server([11]).ask, 0, '')), [11])
  assert.deepEqual(ids(await askPicks(server([11, 12]).ask, 0, '')), [11, 12])
  assert.deepEqual(ids(await askPicks(server([11, 12, 13]).ask, 0, '')), [11, 12, 13])
  // With four, a shuffle goes round: the one not seen yet, then the first two.
  assert.deepEqual(ids(await askPicks(server([11, 12, 13, 14]).ask, 3, today)), [14, 11, 12])
})

test('askPicks asks again from 0 when the answers are of different days', async () => {
  const s = server([11, 12, 13, 14, 15], (call) => (call < 2 ? today : tomorrow))
  const p = await askPicks(s.ask, 3, today)
  assert.deepEqual(s.asked, [3, 4, 5, 0, 1, 2])
  assert.deepEqual([p?.day, p?.skip, ids(p)], [tomorrow, 0, [11, 12, 13]])

  // From 0 too: two of the three would be another day's.
  const first = server([11, 12, 13, 14], (call) => (call < 1 ? today : tomorrow))
  assert.equal((await askPicks(first.ask, 0, ''))?.day, tomorrow)
  assert.deepEqual(first.asked, [0, 1, 2, 0, 1, 2])
})

test('askPicks starts a new day at 0', async () => {
  const s = server([11, 12, 13, 14, 15], () => tomorrow)
  const p = await askPicks(s.ask, 3, today)
  assert.deepEqual(s.asked, [3, 4, 5, 0, 1, 2])
  assert.deepEqual([p?.day, p?.skip], [tomorrow, 0])

  // Already at 0, the answers are the new day's first.
  const first = server([11, 12, 13, 14, 15], () => tomorrow)
  assert.equal((await askPicks(first.ask, 0, today))?.day, tomorrow)
  assert.deepEqual(first.asked, [0, 1, 2])
})

test('askPicks gives nothing unless every call answers', async () => {
  for (const call of [0, 1, 2]) assert.equal(await askPicks(server([11, 12, 13], undefined, [call]).ask, 0, ''), null)
  // Nor when asking again fails, or spans two days once more.
  assert.equal(await askPicks(server([11, 12, 13], () => tomorrow, [4]).ask, 3, today), null)
  assert.equal(await askPicks(server([11, 12, 13], (call) => (call % 2 ? today : tomorrow)).ask, 0, ''), null)
})

test('pickLine names the kind and at most two genres', () => {
  assert.equal(pickLine({ type: 'movie', genres: ['Adventure', 'Drama', 'Comedy'] }), 'Film · Adventure, Drama')
  assert.equal(pickLine({ type: 'series', genres: ['Drama'] }), 'Series · Drama')
  assert.equal(pickLine({ type: 'movie', genres: [] }), 'Film')
  assert.equal(pickLine({ type: 'series' }), 'Series')
})

test('the skip is remembered for one person, until it is cleared', () => {
  assert.deepEqual(rememberedPick(1), { day: '', skip: 0 })
  rememberPick(1, today, 6)
  assert.deepEqual(rememberedPick(1), { day: today, skip: 6 })
  assert.deepEqual(rememberedPick(2), { day: '', skip: 0 })
  assert.deepEqual(rememberedPick(1), { day: '', skip: 0 })
  rememberPick(1, today, 3)
  clearRememberedPick()
  assert.deepEqual(rememberedPick(1), { day: '', skip: 0 })
})
