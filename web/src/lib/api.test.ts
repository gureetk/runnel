// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { api, ApiError, approval, call, clientHeader, setPageVersion } from './api.ts'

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

test('an approval always says what the device may do, and playback unless asked', () => {
  assert.deepEqual(approval('K7Q2M9', undefined, false), { code: 'K7Q2M9', scope: 'playback' })
  assert.deepEqual(approval('K7Q2M9', 2, false), { code: 'K7Q2M9', user_id: 2, scope: 'playback' })
  assert.deepEqual(approval('K7Q2M9', undefined, true), { code: 'K7Q2M9', scope: 'full' })
  assert.deepEqual(approval('K7Q2M9', 2, true), { code: 'K7Q2M9', user_id: 2, scope: 'full' })
})

test('the calls that carry a scope or the switch send them, with the token in the header alone', async () => {
  const seen: { url: string; auth: string | undefined; body: unknown }[] = []
  const real = globalThis.fetch
  globalThis.fetch = (async (url: string, init: { headers: Record<string, string>; body?: string }) => {
    seen.push({ url, auth: init.headers.Authorization, body: init.body === undefined ? undefined : JSON.parse(init.body) })
    return new Response(null, { status: 204 })
  }) as unknown as typeof fetch
  try {
    await api.approve('rn_x', 'K7Q2M9')
    await api.approve('rn_x', 'K7Q2M9', 3, true)
    await api.changePassword('rn_x', 'old horse', 'a new long horse', true)
    await api.changePassword('rn_x', 'old horse', 'a new long horse', false)
  } finally {
    globalThis.fetch = real
  }
  assert.deepEqual(seen, [
    { url: '/api/v1/auth/pair/approve', auth: 'Bearer rn_x', body: { code: 'K7Q2M9', scope: 'playback' } },
    { url: '/api/v1/auth/pair/approve', auth: 'Bearer rn_x', body: { code: 'K7Q2M9', user_id: 3, scope: 'full' } },
    { url: '/api/v1/auth/me/password', auth: 'Bearer rn_x', body: { current: 'old horse', new: 'a new long horse', sign_out_others: true } },
    { url: '/api/v1/auth/me/password', auth: 'Bearer rn_x', body: { current: 'old horse', new: 'a new long horse', sign_out_others: false } },
  ])
})
