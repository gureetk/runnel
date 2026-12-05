// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { query, read, sortText, write, listQuery, readList, writeList, crumbs, readVideos, videosQuery, writeVideos } from './browse.ts'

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
  assert.deepEqual(q, { library: 3, type: undefined, played: false, genre: undefined, sort: 'date', order: 'desc' })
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
  assert.deepEqual(listQuery({ type: '', sort: 'listed' }), { list: true, type: undefined, sort: 'listed', order: 'desc' })
})

test('a home-videos library by folder', () => {
  assert.deepEqual(readVideos(new URLSearchParams('folder=/2019//Summer/&unwatched=1&sort=date&order=asc')), { folder: '2019/Summer', unwatched: true, sort: 'date-asc' })
  assert.deepEqual(readVideos(new URLSearchParams('')), { folder: '', unwatched: false, sort: 'date' })
  assert.equal(writeVideos({ folder: '2019/Summer', unwatched: false, sort: 'date' }), '?folder=2019/Summer')
  assert.equal(writeVideos({ folder: '', unwatched: true, sort: 'title' }), '?unwatched=1&sort=title')
  assert.deepEqual(videosQuery(4, { folder: '', unwatched: true, sort: 'date' }), { library: 4, folder: '/', played: false, sort: 'date', order: 'desc' })
  assert.deepEqual(videosQuery(4, { folder: '2019/Summer', unwatched: false, sort: 'title' }), { library: 4, folder: '2019/Summer', played: undefined, sort: 'title', order: 'asc' })
  assert.deepEqual(crumbs('2019/Summer'), [
    { name: '2019', path: '2019' },
    { name: 'Summer', path: '2019/Summer' },
  ])
  assert.deepEqual(crumbs(''), [])
})
