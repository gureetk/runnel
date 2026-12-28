// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { Library } from './api.ts'
import { LibrariesLoader, type LibrariesState } from './libraries.ts'

const settle = () => new Promise((done) => setImmediate(done))

const lib = (id: number, name: string): Library => ({
  id,
  name,
  kind: 'movies',
  new_on_home: true,
  items: 1,
  unplayed: 1,
  formats: [],
  roots: [{ id, available: true }],
  seq: 1,
})

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

test('switching person empties the held list before asking and keeps it empty across a failed retry', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let token: string | null = 'tok_admin'
  let state: LibrariesState = { list: [], loaded: false, owner: null }
  const calls: { token: string; d: ReturnType<typeof deferred<{ libraries: Library[] }>> }[] = []

  const loader = new LibrariesLoader({
    currentToken: () => token,
    fetch: (tok) => {
      const d = deferred<{ libraries: Library[] }>()
      calls.push({ token: tok, d })
      return d.promise
    },
    onChange: (s) => (state = s),
  })

  // Admin loads two libraries.
  const first = loader.load()
  assert.equal(calls.length, 1)
  assert.equal(loader.loaded(), false)
  calls[0].d.resolve({ libraries: [lib(1, 'Public Shelf'), lib(2, 'Hidden Vault')] })
  await first
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Public Shelf', 'Hidden Vault'])

  // Switch to a limited person: even before load() runs, the admin's list is not visible.
  token = 'tok_noor'
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])

  // load() empties the stored state before awaiting the slow response.
  const second = loader.load()
  assert.equal(state.loaded, false)
  assert.deepEqual(state.list, [])
  assert.equal(state.owner, null)
  assert.equal(calls.length, 2)
  assert.equal(calls[1].token, 'tok_noor')

  // The request for the new person fails: list stays empty and loaded stays false.
  calls[1].d.reject(new Error('network'))
  await second
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])
  assert.equal(state.loaded, false)
  assert.deepEqual(state.list, [])

  // Retry fires after 3000 ms and succeeds with only the allowed library.
  t.mock.timers.tick(3000)
  await settle()
  assert.equal(calls.length, 3)
  assert.equal(calls[2].token, 'tok_noor')
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])
  calls[2].d.resolve({ libraries: [lib(1, 'Public Shelf')] })
  await settle()
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Public Shelf'])
})

test('refreshing for the same person keeps the list on screen while asking', async () => {
  let token: string | null = 'tok_admin'
  let state: LibrariesState = { list: [], loaded: false, owner: null }
  const calls: ReturnType<typeof deferred<{ libraries: Library[] }>>[] = []

  const loader = new LibrariesLoader({
    currentToken: () => token,
    fetch: () => {
      const d = deferred<{ libraries: Library[] }>()
      calls.push(d)
      return d.promise
    },
    onChange: (s) => (state = s),
  })

  const first = loader.load()
  calls[0].resolve({ libraries: [lib(1, 'Public Shelf')] })
  await first
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Public Shelf'])

  // Forced refresh (visibilitychange / load(true)) keeps the existing list visible while in-flight.
  const refresh = loader.load(true)
  assert.equal(calls.length, 2)
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Public Shelf'])
  assert.equal(state.loaded, true)

  calls[1].resolve({ libraries: [lib(1, 'Public Shelf'), lib(2, 'New Shelf')] })
  await refresh
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Public Shelf', 'New Shelf'])

  // Signing out clears the list.
  token = null
  await loader.load()
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])
  assert.equal(state.loaded, false)
  assert.deepEqual(state.list, [])
})

test('a late answer from an earlier person is ignored after switching back', async () => {
  let token: string | null = 'tok_a'
  const calls: { token: string; d: ReturnType<typeof deferred<{ libraries: Library[] }>> }[] = []

  const loader = new LibrariesLoader({
    currentToken: () => token,
    fetch: (tok) => {
      const d = deferred<{ libraries: Library[] }>()
      calls.push({ token: tok, d })
      return d.promise
    },
    onChange: () => {},
  })

  const reqA1 = loader.load()
  token = 'tok_b'
  const reqB = loader.load()
  token = 'tok_a'
  const reqA2 = loader.load()

  // Late answer from the first A request must not populate state ahead of reqA2.
  calls[0].d.resolve({ libraries: [lib(99, 'Stale')] })
  await reqA1
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])

  // Late answer from B must be ignored too.
  calls[1].d.resolve({ libraries: [lib(2, 'Other')] })
  await reqB
  assert.equal(loader.loaded(), false)
  assert.deepEqual(loader.list(), [])

  // Current request settles.
  calls[2].d.resolve({ libraries: [lib(1, 'Fresh')] })
  await reqA2
  assert.equal(loader.loaded(), true)
  assert.deepEqual(loader.list().map((l) => l.name), ['Fresh'])
})
