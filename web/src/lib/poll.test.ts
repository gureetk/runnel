// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { patience, poll } from './poll.ts'

// settle lets the promises that are ready run.
const settle = () => new Promise((done) => setImmediate(done))

test('the next call waits for the answer, and a hidden page asks nothing', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let calls = 0
  let answer = () => {}
  let hidden = false
  const stop = poll(
    () => {
      calls++
      return new Promise<void>((done) => (answer = done))
    },
    5000,
    () => hidden,
  )
  await settle()
  assert.equal(calls, 1)
  // Not asked again while the first call is still out.
  t.mock.timers.tick(20_000)
  await settle()
  assert.equal(calls, 1)
  answer()
  await settle()
  t.mock.timers.tick(5000)
  await settle()
  assert.equal(calls, 2)

  // A call that never ends does not stop the asking.
  t.mock.timers.tick(patience)
  await settle()
  t.mock.timers.tick(5000)
  await settle()
  assert.equal(calls, 3)

  answer()
  await settle()
  hidden = true
  t.mock.timers.tick(5000)
  await settle()
  assert.equal(calls, 3)
  hidden = false
  t.mock.timers.tick(5000)
  await settle()
  assert.equal(calls, 4)

  stop()
  answer()
  await settle()
  t.mock.timers.tick(60_000)
  await settle()
  assert.equal(calls, 4)
})

test('a call that fails is tried again', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let calls = 0
  const stop = poll(
    () => {
      calls++
      throw new Error('away')
    },
    5000,
    () => false,
  )
  await settle()
  t.mock.timers.tick(5000)
  await settle()
  assert.equal(calls, 2)
  stop()
})
