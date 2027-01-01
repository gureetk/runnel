// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { count, day, entries, libraryCount, scanLine, tooMany } from './words.ts'

test('counts read as the design writes them', () => {
  assert.equal(count(1284, 'film', 'films'), '1,284 films')
  assert.equal(count(1, 'film', 'films'), '1 film')
  assert.equal(count(0, 'film', 'films'), '0 films')
  assert.equal(libraryCount({ kind: 'shows', items: 41 }), '41 series')
  assert.equal(libraryCount({ kind: 'videos', items: 1 }), '1 video')
  assert.equal(libraryCount({ kind: 'mixed', items: 253 }), '253 titles')
})

test('days read from now', () => {
  const now = new Date(2026, 10, 29, 10, 42)
  assert.equal(day(new Date(2026, 10, 29, 0, 1).getTime(), now), 'today')
  assert.equal(day(new Date(2026, 10, 28, 23, 59).getTime(), now), 'yesterday')
  assert.equal(day(new Date(2026, 10, 27, 12).getTime(), now), 'on 27 November')
  assert.equal(day(new Date(2025, 11, 31, 12).getTime(), now), 'on 31 December 2025')
})

test('a folder says what it holds', () => {
  assert.equal(entries(null), 'The server cannot read it')
  assert.equal(entries(0), 'Empty')
  assert.equal(entries(1), '1 file or folder')
  assert.equal(entries(1284), '1,284 files and folders')
})

test("a library's scan in a sentence", () => {
  const l = { name: 'Films', kind: 'movies' as const, items: 0, roots: [] }
  assert.equal(scanLine({ ...l, scan: { state: 'walking' } }), 'Films is being scanned: looking through its folders.')
  assert.equal(scanLine({ ...l, scan: { state: 'probing', done: 214, total: 1284 } }), 'Films is being scanned: 214 of 1,284 files read so far.')
  assert.equal(scanLine({ ...l, items: 103, scan: { state: 'idle' } }), 'Films is scanned: it holds 103 films.')
  const away = { id: 1, path: '/srv/films', available: false, last_scan: { at: 1, ms: 1, added: 0, changed: 0, removed: 0, error: 'the folder is away' } }
  assert.equal(scanLine({ ...l, roots: [away], scan: { state: 'failed' } }), 'Films could not be scanned: the folder is away.')
})

test('too many tries says how long to wait', () => {
  assert.equal(tooMany(null), 'Too many tries. Wait a minute and try again.')
  assert.equal(tooMany(12), 'Too many tries. Wait a minute and try again.')
  assert.equal(tooMany(60), 'Too many tries. Wait a minute and try again.')
  assert.equal(tooMany(61), 'Too many tries. Wait 2 minutes and try again.')
  assert.equal(tooMany(600), 'Too many tries. Wait 10 minutes and try again.')
})
