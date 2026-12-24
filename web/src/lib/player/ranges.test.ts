// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { covers, endAfter, startAfter, type Ranges } from './ranges.ts'

const ranges = (...r: [number, number][]): Ranges => ({ length: r.length, start: (i) => r[i][0], end: (i) => r[i][1] })

test('what is held around a place', () => {
  const r = ranges([10, 40], [100, 130])
  assert.equal(covers(r, 10), true)
  assert.equal(covers(r, 39.9), false)
  assert.equal(covers(r, 50), false)
  assert.equal(covers(ranges(), 0), false)
  assert.deepEqual([startAfter(r, 12), endAfter(r, 12)], [10, 40])
  assert.deepEqual([startAfter(r, 60), endAfter(r, 60)], [100, 130])
  assert.deepEqual([startAfter(r, 40.2), endAfter(r, 40.2)], [10, 40])
  assert.equal(endAfter(r, 200), null)
})
