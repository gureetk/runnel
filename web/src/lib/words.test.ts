// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { count, libraryCount } from './words.ts'

test('counts read as the design writes them', () => {
  assert.equal(count(1284, 'film', 'films'), '1,284 films')
  assert.equal(count(1, 'film', 'films'), '1 film')
  assert.equal(count(0, 'film', 'films'), '0 films')
  assert.equal(libraryCount({ kind: 'shows', items: 41 }), '41 series')
  assert.equal(libraryCount({ kind: 'videos', items: 1 }), '1 video')
  assert.equal(libraryCount({ kind: 'mixed', items: 253 }), '253 titles')
})
