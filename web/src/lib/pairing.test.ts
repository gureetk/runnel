// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { boxes, cleanCode, signedInAs } from './pairing.ts'

test('a code as typed or pasted', () => {
  assert.equal(cleanCode('k7q2m9'), 'K7Q2M9')
  assert.equal(cleanCode('K7Q-2M9'), 'K7Q2M9')
  assert.equal(cleanCode(' k7q 2m9 '), 'K7Q2M9')
  assert.equal(cleanCode('K7Q2M9XD'), 'K7Q2M9')
  // Look-alikes are not in the alphabet.
  assert.equal(cleanCode('O0I1L'), '')
  assert.equal(cleanCode('K7'), 'K7')
})

test('the boxes', () => {
  assert.deepEqual(boxes('K7'), ['K', '7', '', '', '', ''])
})

test('what a device that was let in may do', () => {
  // Someone who is not an admin has no server to manage: nothing is said.
  assert.equal(signedInAs('noor', false, false), 'As noor.')
  assert.equal(signedInAs('noor', false, true), 'As noor.')
  // An admin's device browses and plays, unless it was let in for more.
  assert.equal(signedInAs('ada', true, false), 'As ada, to browse and play. It cannot manage the server.')
  assert.equal(signedInAs('ada', true, true), 'As ada. It can manage the server.')
})
