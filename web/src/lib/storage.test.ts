// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { memory, usable } from './storage.ts'

test('a browser that blocks storage still has somewhere to keep things', () => {
  // Blocked: the browser throws at the getter, or at the first write.
  const atTheGetter = usable(() => {
    throw new Error('SecurityError')
  })
  const full = { ...memory(), setItem: () => assert.fail('QuotaExceededError') }
  const atAWrite = usable(() => full)
  for (const s of [atTheGetter, atAWrite]) {
    assert.equal(s.getItem('a'), null)
    s.setItem('a', '1')
    s.setItem('b', '2')
    assert.equal(s.getItem('a'), '1')
    assert.deepEqual([s.length, s.key(0), s.key(1), s.key(2)], [2, 'a', 'b', null])
    s.removeItem('a')
    assert.equal(s.getItem('a'), null)
  }
  // Where it works it is the browser's own, and the probe is not left in it.
  const own = memory()
  assert.equal(usable(() => own), own)
  assert.equal(own.length, 0)
})
