// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { query, read, sortText, write, listQuery, readList, writeList } from './browse.ts'

test('filters go to the address and back', () => {
  const f = read(new URLSearchParams('type=series&unwatched=1&genre=Drama&sort=added&order=asc'), 'mixed')
  assert.deepEqual(f, { type: 'series', unwatched: true, genre: 'Drama', sort: 'added-asc' })
  assert.equal(write(f), '?type=series&unwatched=1&genre=Drama&sort=added&order=asc')
  assert.equal(write(read(new URLSearchParams(''), 'movies')), '')
  assert.equal(write(read(new URLSearchParams('sort=rating'), 'movies')), '?sort=rating')
})

test('a type is only for a mixed library, and an unknown sort is the default', () => {
  assert.equal(read(new URLSearchParams('type=series'), 'movies').type, '')
  assert.equal(read(new URLSearchParams('sort=nonsense'), 'movies').sort, 'title')
})

test('what GET /items is asked', () => {
  const q = query(3, read(new URLSearchParams('unwatched=1&sort=date'), 'shows'))
  assert.deepEqual(q, { library: 3, type: undefined, played: 0, genre: undefined, sort: 'date', order: 'desc' })
})

test('the sort chip names the sort', () => {
  assert.equal(sortText('title'), 'Sort: Title')
  assert.equal(sortText('title-desc'), 'Sort: Title, Z to A')
  assert.equal(sortText('added-asc'), 'Sort: Date added, oldest first')
  assert.equal(sortText('rating'), 'Sort: Rating')
})

test('My list in the address', () => {
  assert.deepEqual(readList(new URLSearchParams('type=series&sort=title')), { type: 'series', sort: 'title' })
  assert.deepEqual(readList(new URLSearchParams('type=season&sort=x')), { type: '', sort: 'listed' })
  assert.equal(writeList({ type: '', sort: 'listed' }), '')
  assert.equal(writeList({ type: 'video', sort: 'title' }), '?type=video&sort=title')
  assert.deepEqual(listQuery({ type: '', sort: 'listed' }), { list: 1, type: undefined, sort: 'listed', order: 'desc' })
})
