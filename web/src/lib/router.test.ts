// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { after, internal, route } from './router.ts'

test('addresses name pages', () => {
  assert.deepEqual(route('/'), { page: 'home' })
  assert.deepEqual(route('/sign-in'), { page: 'sign-in' })
  assert.deepEqual(route('/who'), { page: 'who' })
  assert.deepEqual(route('/setup'), { page: 'setup', step: '' })
  assert.deepEqual(route('/setup/key'), { page: 'setup', step: 'key' })
  assert.deepEqual(route('/setup/done/'), { page: 'setup', step: 'done' })
  assert.deepEqual(route('/library/12'), { page: 'library', id: 12 })
  assert.deepEqual(route('/library/12/'), { page: 'library', id: 12 })
  assert.deepEqual(route('/libraries'), { page: 'libraries' })
  assert.deepEqual(route('/server'), { page: 'server', section: '', rest: [] })
  assert.deepEqual(route('/server/libraries/3/names'), { page: 'server', section: 'libraries', rest: ['3', 'names'] })
  for (const p of ['/library/0', '/library/x', '/library/1/2', '/nothing', '/sign-in/x', '/library/%zz', '/setup/keys', '/setup/key/2']) {
    assert.deepEqual(route(p), { page: 'not-found' }, p)
  }
})

test('only the page\'s own addresses are followed in place', () => {
  const o = 'http://runnel.test:8610'
  assert.equal(internal(new URL('/library/2', o), o), true)
  assert.equal(internal(new URL('/server/review?state=review', o), o), true)
  for (const p of ['/api/v1/server', '/img/x', '/assets/a.js', '/licences.txt', '/healthz']) {
    assert.equal(internal(new URL(p, o), o), false, p)
  }
  assert.equal(internal(new URL('https://www.themoviedb.org/'), o), false)
})

test('browsing addresses', () => {
  assert.deepEqual(route('/search'), { page: 'search' })
  assert.deepEqual(route('/genre/Science%20Fiction'), { page: 'genre', name: 'Science Fiction' })
  assert.deepEqual(route('/genre'), { page: 'not-found' })
  assert.deepEqual(route('/home/next-up'), { page: 'home-row', row: 'next-up' })
  assert.deepEqual(route('/home/elsewhere'), { page: 'not-found' })
})

test('item, person and My list', () => {
  assert.deepEqual(route('/item/4812'), { page: 'item', id: 4812 })
  assert.deepEqual(route('/person/811'), { page: 'person', id: 811 })
  assert.deepEqual(route('/play/4812'), { page: 'play', id: 4812 })
  assert.deepEqual(route('/play/x'), { page: 'not-found' })
  assert.deepEqual(route('/my-list'), { page: 'my-list' })
  assert.deepEqual(route('/item/0'), { page: 'not-found' })
  assert.deepEqual(route('/item/12/x'), { page: 'not-found' })
  assert.deepEqual(route('/person/'), { page: 'not-found' })
  assert.deepEqual(route('/my-list/1'), { page: 'not-found' })
  assert.deepEqual(route('/settings'), { page: 'settings', section: '' })
  assert.deepEqual(route('/settings/languages'), { page: 'settings', section: 'languages' })
  assert.deepEqual(route('/settings/nothing'), { page: 'not-found' })
  assert.deepEqual(route('/settings/about/more'), { page: 'not-found' })
  assert.deepEqual(route('/settings/pair'), { page: 'settings', section: 'pair' })
  assert.deepEqual(route('/pair'), { page: 'pair' })
  assert.deepEqual(route('/pair/K7Q2M9'), { page: 'not-found' })
})

test('only a path of this server is gone on to', () => {
  for (const p of ['/', '/library/2?genre=Drama', '/pair?code=ABC']) assert.equal(after(p), p)
  for (const p of [null, '', 'library/2', 'https://elsewhere.example/', '//elsewhere.example/', '/\\elsewhere.example/', '/\t/elsewhere.example/', 'javascript:alert(1)'])
    assert.equal(after(p), '/', String(p))
})
