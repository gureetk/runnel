// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { boxes, cleanCode } from './pairing.ts'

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
