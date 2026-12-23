// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { chosen, colour, initial, parsePeople, withPerson, withoutPerson } from './people.ts'

const ada = { token: 'rn_a', user: { id: 1, name: 'ada', is_admin: true } }
const noor = { token: 'rn_n', user: { id: 2, name: 'noor', is_admin: false } }

test('people are kept one entry each, a new sign-in replacing the old', () => {
  let p = withPerson([], ada)
  p = withPerson(p, noor)
  p = withPerson(p, { ...ada, token: 'rn_a2' })
  assert.deepEqual(p.map((x) => [x.id, x.token]), [[1, 'rn_a2'], [2, 'rn_n']])
  assert.deepEqual(withoutPerson(p, 1).map((x) => x.id), [2])
})

test('what is kept is read back, and anything else is nobody', () => {
  const p = withPerson([], ada)
  assert.deepEqual(parsePeople(JSON.stringify(p)), p)
  assert.deepEqual(parsePeople('not json'), [])
  assert.deepEqual(parsePeople('{"id":1}'), [])
  assert.deepEqual(parsePeople('[{"id":"1","name":"x","token":"t","is_admin":false}]'), [])
  assert.deepEqual(parsePeople(null), [])
})

test('a tab shows its choice, the only person, or asks', () => {
  const one = withPerson([], ada)
  const two = withPerson(one, noor)
  assert.equal(chosen(one, null)?.id, 1)
  assert.equal(chosen(two, null), null)
  assert.equal(chosen(two, 2)?.id, 2)
  assert.equal(chosen(two, 7), null)
  assert.equal(chosen([], 1), null)
  // The person this tab showed has gone: it asks, even with one left.
  assert.equal(chosen(one, 2), null)
})

test('a person has the same colour everywhere, and an initial', () => {
  assert.equal(colour(1), 'var(--person-1)')
  assert.equal(colour(6), 'var(--person-6)')
  assert.equal(colour(7), 'var(--person-1)')
  assert.equal(initial(' ada'), 'A')
  assert.equal(initial('élise'), 'É')
  assert.equal(initial(''), '?')
})
