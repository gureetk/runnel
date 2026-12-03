// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ago, how, mb, position, progress, taskLine, taskName, uptime } from './admin.ts'

test('uptime, memory, a position', () => {
  const now = 1_800_000_000_000
  assert.equal(uptime(now - 12 * 60_000, now), 'up 12 min')
  assert.equal(uptime(now - 3 * 3_600_000, now), 'up 3 h')
  assert.equal(uptime(now - 6 * 86_400_000, now), 'up 6 days')
  assert.equal(mb(25_165_824), '24')
  assert.equal(mb(19_293_798), '18.4')
  assert.equal(mb(430_000_000), '410')
  assert.equal(position(518_000), '8:38')
  assert.equal(position(3_850_000), '1:04:10')
  assert.equal(ago(now - 30_000, now), 'just now')
  assert.equal(ago(now - 120_000, now), '2 min ago')
})

test('a task as an admin reads it', () => {
  const libs = (id: number) => (id === 1 ? 'Films' : undefined)
  assert.equal(taskName({ kind: 'fetch', library_id: 1 }, libs), 'Fetch details · Films')
  assert.equal(taskName({ kind: 'import', library_id: null }, libs), 'Import from Jellyfin')
  assert.equal(taskLine({ state: 'paused', paused_by: 'playback', since: 0 }), 'Waiting while something plays')
  assert.equal(progress({ state: 'running', done: 1108, total: 1790 }), '1,108 of 1,790')
  assert.equal(progress({ state: 'paused', done: 0, total: 212 }), '212 left')
})

test('how a playback is played', () => {
  assert.deepEqual(how({ transcode: null }), { label: 'Played as it is', tone: 'ok' })
  assert.equal(how({ transcode: { state: 'streaming', v: 'hevc', depth: 10, encoder: 'hevc_vaapi', memory: 1 } }).label, 'Re-encoded · HEVC 10-bit')
})

test('a library as an admin reads it', async () => {
  const { items, lastScan, state, removing, readAs, showQuery, className } = await import('./libraryadmin.ts')
  const now = 1_800_000_000_000
  const scan = (at: number, added = 0, changed = 0, removed = 0, error: string | null = null) => ({ at, ms: 10, added, changed, removed, error })
  assert.equal(items({ kind: 'movies', items: 1284 }), '1,284 films')
  assert.equal(items({ kind: 'shows', items: 1 }), '1 series')
  assert.equal(items({ kind: 'mixed', items: 41 }), '41 films and series')
  assert.deepEqual(lastScan({ roots: [] }, now), { when: 'Not yet', found: '', error: false })
  const root = (last_scan: ReturnType<typeof scan> | null, available = true) => ({ id: 1, path: '/m', available, last_scan })
  assert.deepEqual(lastScan({ roots: [root(scan(now - 120_000))] }, now), { when: '2 min ago', found: 'No changes', error: false })
  assert.deepEqual(lastScan({ roots: [root(scan(now - 30_000, 2, 0, 1)), root(scan(now - 9_000_000, 5))] }, now), {
    when: 'Just now',
    found: '2 files added, 1 file removed',
    error: false,
  })
  assert.equal(lastScan({ roots: [root(scan(now - 30_000, 0, 0, 0, 'the folder is not there'))] }, now).error, true)
  assert.deepEqual(state({ scan: { state: 'probing', done: 62, total: 100 }, roots: [root(null)] }), { label: 'Scanning 62%', tone: 'busy' })
  assert.deepEqual(state({ scan: { state: 'failed' }, roots: [root(null, false)] }), { label: 'Folder away', tone: 'warn' })
  assert.deepEqual(state({ scan: { state: 'failed' }, roots: [root(null)] }), { label: 'Failed', tone: 'error' })
  assert.deepEqual(state({ scan: { state: 'idle' }, roots: [root(null)] }), { label: 'Idle', tone: 'plain' })
  assert.equal(removing({ kind: 'shows', items: 41 }), "Its 41 series and everyone's progress in them are removed from Runnel. The files stay on disk.")
  const f = { file_id: 1, library_id: 1, path: 'a', title: 'Salt Road', year: 2010, season: 1, episode: 7 }
  assert.equal(readAs({ ...f, class: 'guess' }), 'Salt Road (2010) S01E07')
  assert.equal(readAs({ ...f, class: 'explicit', episode_end: 8 }), 'Salt Road (2010) S01E07-E08')
  assert.equal(readAs({ ...f, class: 'unnumbered', episode: null }), 'Salt Road (2010) S01, no episode number')
  assert.equal(readAs({ ...f, class: 'none' }), 'No item')
  assert.equal(readAs({ ...f, class: 'explicit', season: null, episode: null }), 'Salt Road (2010)')
  assert.deepEqual(showQuery(''), {})
  assert.deepEqual(showQuery('noted'), { noted: true })
  assert.deepEqual(showQuery('all'), { class: 'all' })
  assert.deepEqual(showQuery('dash'), { class: 'dash' })
  assert.deepEqual(showQuery('nonsense'), {})
  assert.equal(className('anchored'), 'After the title')
})

test('people and devices as an admin reads them', async () => {
  const { role, devices, waiting, lastAdmin } = await import('./peopleadmin.ts')
  assert.equal(role({ is_admin: true }), 'Admin')
  assert.equal(role({ is_admin: false }), 'Person')
  assert.equal(devices(0), 'None')
  assert.equal(devices(1), '1 device')
  assert.equal(devices(3), '3 devices')
  const d = (name: string) => ({ device: { name, client: 'runnel-androidtv/1.0.0' } })
  assert.equal(waiting([]), '')
  assert.equal(waiting([d('Bedroom TV')]), 'Bedroom TV is waiting to sign in with a code.')
  assert.equal(waiting([d('Bedroom TV'), d('Den TV'), d('Hall TV')]), '3 devices are waiting to sign in with a code: Bedroom TV, Den TV and Hall TV.')
  const ada = { id: 1, is_admin: true }
  assert.equal(lastAdmin(ada, [ada, { is_admin: false }]), true)
  assert.equal(lastAdmin(ada, [ada, { is_admin: true }]), false)
  assert.equal(lastAdmin({ id: 2, is_admin: false }, [ada]), false)
})

test('review and match as an admin reads it', async () => {
  const { why, pill, kindName, sample, mapped, offset, score } = await import('./reviewadmin.ts')
  assert.equal(why({ reason: 'no_results', candidates: 0 }), 'No results')
  assert.equal(why({ reason: 'low_score', candidates: 2, best: 0.86 }), '2 candidates, best 0.86')
  assert.equal(why({ reason: 'too_close', candidates: 2, best: 0.9, second: 0.9 }), '2 candidates too close to tell apart, 0.90 and 0.90')
  assert.equal(why({ reason: 'unmapped', files: 3 }), "3 files do not map to TMDB's episodes")
  assert.equal(why({ reason: 'unnumbered' }), 'An episode without a number')
  assert.deepEqual(pill('unmatched'), { label: 'Unmatched', tone: 'error' })
  assert.deepEqual(pill('review'), { label: 'Not sure', tone: 'warn' })
  assert.equal(kindName('movie'), 'Film')
  assert.equal(score(1), '1.00')
  assert.equal(sample({ n: 1, file: 'a', season: 1, episode: 1, title: 'The Long Swim' }), 'File 1 → S1 E1 · The Long Swim')
  assert.equal(sample({ n: 113, file: 'a', season: null, episode: null, title: null }), 'File 113 → does not map')
  assert.equal(mapped({ files: 112, mapped: 112, unmapped: 0 }), '112 files, all of them map')
  assert.equal(mapped({ files: 112, mapped: 100, unmapped: 12 }), '112 files: 100 map, 12 do not')
  assert.equal(offset(''), 0)
  assert.equal(offset('-2'), -2)
  assert.ok(Number.isNaN(offset('two')))
})

test('an import from Jellyfin as an admin reads it', async () => {
  const { firstMapping, users, paths, pathProblem, share, statesLine, typeName } = await import('./importadmin.ts')
  assert.deepEqual(firstMapping(['Ada', 'Sam'], ['ada', 'noor']), { Ada: 'ada', Sam: '' })
  assert.deepEqual(users({ Ada: 'ada', Sam: '' }), { Ada: 'ada' })
  assert.deepEqual(paths([{ from: ' /media ', to: '/srv/media' }, { from: '', to: '' }]), [{ from: '/media', to: '/srv/media' }])
  assert.equal(pathProblem({ from: '', to: '' }), '')
  assert.equal(pathProblem({ from: '/media', to: '' }), 'Fill in both, or neither.')
  assert.equal(pathProblem({ from: 'media', to: '/srv' }), 'Both are absolute paths, starting with /.')
  assert.equal(share({ joined: 10480, not_joined: 11 }), '99% of 10,491')
  assert.equal(statesLine({ ada: 5120, noor: 2210 }), 'ada 5,120 · noor 2,210')
  assert.equal(statesLine({}), 'Nobody mapped')
  assert.equal(typeName('episode'), 'Episode')
})
