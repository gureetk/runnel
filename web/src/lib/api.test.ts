// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ApiError, call, clientHeader, setPageVersion } from './api.ts'

test('the client header names the app, its version and its platform', () => {
  assert.equal(clientHeader('v0.4.0'), 'runnel-web/v0.4.0 (web)')
  assert.equal(clientHeader('dev'), 'runnel-web/dev (web)')
  // Before GET /server has answered the version is not known: no header.
  assert.equal(clientHeader(''), null)
})

test('every call sends it once the page knows its version, and none before', async () => {
  const seen: (string | null)[] = []
  const real = globalThis.fetch
  globalThis.fetch = (async (_url: string, init: { headers: Record<string, string> }) => {
    seen.push(init.headers['X-Runnel-Client'] ?? null)
    return new Response('{}', { status: 200 })
  }) as unknown as typeof fetch
  try {
    await call('GET', '/server')
    setPageVersion('v0.4.0')
    await call('GET', '/libraries', { token: 'rn_x' })
  } finally {
    globalThis.fetch = real
    setPageVersion('')
  }
  assert.deepEqual(seen, [null, 'runnel-web/v0.4.0 (web)'])
})

test('a client too old is an error with its code, as any other', async () => {
  const real = globalThis.fetch
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({ error: { code: 'client_too_old', message: 'update the app' }, min_client: { 'runnel-web': '1.0.0' } }), {
      status: 400,
    })) as unknown as typeof fetch
  try {
    await assert.rejects(call('GET', '/home'), (e: unknown) => e instanceof ApiError && e.status === 400 && e.code === 'client_too_old')
  } finally {
    globalThis.fetch = real
  }
})
