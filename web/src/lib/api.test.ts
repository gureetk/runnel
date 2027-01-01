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

test('the calls go to the names of the API: prefs under the item, many marked by a PUT, a boolean written as JSON writes it', async () => {
  const seen: { method: string; url: string; body: unknown }[] = []
  const real = globalThis.fetch
  globalThis.fetch = (async (url: string, init: { method: string; body?: string }) => {
    seen.push({ method: init.method, url, body: init.body === undefined ? undefined : JSON.parse(init.body) })
    return new Response(JSON.stringify({ previous: [], seq: 12 }), { status: 200 })
  }) as unknown as typeof fetch
  const prefs = { audio_lang: 'jpn', audio_title: null, audio_channels: null, sub_lang: null, sub_title: null, sub_forced: null, sub_mode: 'off' as const }
  try {
    await api.setItemPrefs('rn_x', 377, prefs)
    await api.resetItemPrefs('rn_x', 377)
    await api.putSeasonPrefs('rn_x', 378, prefs)
    await api.setLibraryPrefs('rn_x', 2, prefs)
    await api.resetLibraryPrefs('rn_x', 2)
    await api.playedMany('rn_x', [4811, 4812], true)
    await api.playedMany('rn_x', [4811], false)
    await api.played('rn_x', 4812, false)
    await api.restore('rn_x', [], 12)
    await api.previewMatch('rn_x', 377, { provider: 'tmdb', value: '1' })
    await api.importReport('rn_x', true)
    await api.importReport('rn_x', false)
    await api.parseReport('rn_x', 1, { noted: true })
    await api.items('rn_x', { list: true, type: 'movie' })
    await api.items('rn_x', { library: 1, played: false })
  } finally {
    globalThis.fetch = real
  }
  assert.deepEqual(seen, [
    { method: 'PUT', url: '/api/v1/items/377/prefs', body: prefs },
    { method: 'DELETE', url: '/api/v1/items/377/prefs', body: undefined },
    { method: 'PUT', url: '/api/v1/items/378/prefs?season_only=true', body: prefs },
    { method: 'PUT', url: '/api/v1/libraries/2/prefs', body: prefs },
    { method: 'DELETE', url: '/api/v1/libraries/2/prefs', body: undefined },
    { method: 'PUT', url: '/api/v1/items/played?return=previous', body: { ids: [4811, 4812], played: true } },
    { method: 'PUT', url: '/api/v1/items/played?return=previous', body: { ids: [4811], played: false } },
    { method: 'DELETE', url: '/api/v1/items/4812/played?return=previous', body: undefined },
    { method: 'PUT', url: '/api/v1/items/state', body: { if_seq: 12, states: [] } },
    { method: 'PUT', url: '/api/v1/admin/items/377/match?dry_run=true', body: { provider: 'tmdb', value: '1' } },
    { method: 'GET', url: '/api/v1/admin/import/jellyfin?full=true', body: undefined },
    { method: 'GET', url: '/api/v1/admin/import/jellyfin', body: undefined },
    { method: 'GET', url: '/api/v1/admin/parse-report?library=1&noted=true', body: undefined },
    { method: 'GET', url: '/api/v1/items?list=true&type=movie', body: undefined },
    { method: 'GET', url: '/api/v1/items?library=1&played=false', body: undefined },
  ])
})

test('a video that no re-encode would mend says why', async () => {
  const { media } = await import('./api.ts')
  const real = globalThis.fetch
  const answer = (body: object) => (globalThis.fetch = (async () => new Response(JSON.stringify(body), { status: 409 })) as unknown as typeof fetch)
  try {
    answer({ error: { code: 'unsupported', message: 'm' }, supported: { video: ['h264'], depth10: [] }, reason: 'dolby_vision' })
    await assert.rejects(media('rn_x', '/files/1/video.mp4'), (e: unknown) => e instanceof ApiError && e.code === 'unsupported' && e.reason === 'dolby_vision')
    answer({ error: { code: 'unsupported', message: 'm' }, supported: { video: [], depth10: [] } })
    await assert.rejects(media('rn_x', '/files/1/video.mp4'), (e: unknown) => e instanceof ApiError && e.code === 'unsupported' && e.reason === undefined)
  } finally {
    globalThis.fetch = real
  }
})
