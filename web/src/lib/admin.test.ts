// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ago, encoders, full, how, mb, position, progress, speed, taskLine, taskName, uptime } from './admin.ts'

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
  assert.equal(
    how({ transcode: { state: 'streaming', v: 'h264', depth: 8, encoder: 'libx264', memory: 1, speed: 0.96, behind: true } }).label,
    'Re-encoded · H.264 8-bit · falling behind',
  )
  assert.equal(
    how({ transcode: { state: 'streaming', v: 'h264', depth: 8, encoder: 'libx264', memory: 1, speed: 0.96, behind: true } }).tone,
    'error',
  )
  assert.equal(how({ transcode: { state: 'streaming', v: 'h264', depth: 8, encoder: 'libx264', memory: 1, speed: 1, behind: false } }).tone, 'warn')
  const at = (x: number | null | undefined) => speed({ transcode: { state: 'streaming', v: 'h264', depth: 8, encoder: 'libx264', memory: 1, speed: x } })
  assert.deepEqual([1.4, 0.96, 0, null, undefined].map(at), ['1.4× real time', '0.96× real time', '0× real time', '', ''])
  assert.equal(speed({ transcode: null }), '')
  assert.equal(encoders(['libx264', 'hevc_vaapi', 'libx264', 'libx264']), 'libx264 ×3, hevc_vaapi')
  assert.equal(encoders(['hevc_vaapi']), 'hevc_vaapi')
  assert.equal(full(null), '')
  assert.equal(full('starting'), 'One is starting')
  assert.equal(full('cpu'), 'No processor time for another')
  assert.equal(full('a reason from a newer server'), 'No room for another')
})

test('a library as an admin reads it', async () => {
  const { items, lastScan, state, removing, removingFolder, emptiedFolder, addedToo, movingFolder, movedLine, readAs, showQuery, className } = await import('./libraryadmin.ts')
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
  // A scan whose changes are held for an admin.
  const { heldChanged, heldLine, heldSince, heldFolder, heldExample, letThrough } = await import('./libraryadmin.ts')
  const held = {
    since: now - 7_200_000,
    removes: 1284,
    folders: [{ root_id: 1, path: '/m/films', removes: 1284 }],
    examples: [
      { type: 'movie' as const, title: 'Paper Comets', path: '/m/films/Paper Comets (2019)', removes: 1, into: '/m/films' },
      { type: 'series' as const, title: 'Harbor Lantern', path: '/m/Harbor Lantern', removes: 13, into: null },
      { type: 'series' as const, title: 'Salt Road', path: '/m/Salt Road', removes: 2, into: null },
    ],
  }
  assert.deepEqual(state({ scan: { state: 'idle' }, roots: [root(null, false)], held }), { label: 'Held', tone: 'warn' })
  assert.deepEqual(state({ scan: { state: 'walking' }, roots: [root(null)], held }), { label: 'Scanning', tone: 'busy' })
  assert.deepEqual(state({ scan: { state: 'idle' }, roots: [root(null)], held: null }), { label: 'Idle', tone: 'plain' })
  assert.equal(heldLine({ name: 'Films', held }), 'A scan of Films would remove or merge 1,284 items at once. The folders they are in are left as they were.')
  assert.equal(
    heldLine({ name: 'Films', held: { ...held, removes: 3 } }),
    'A scan of Films would remove or merge 3 items at once. The folders they are in are left as they were.',
  )
  assert.equal(heldSince(held, now), 'Held 2 h ago')
  assert.equal(heldFolder(held.folders[0]), '/m/films: 1,284 items')
  assert.deepEqual(heldExample(held.examples[0]), { title: 'Paper Comets', fate: 'would become part of /m/films' })
  assert.deepEqual(heldExample(held.examples[1]), { title: 'Harbor Lantern, with 12 episodes', fate: 'would be removed' })
  assert.deepEqual(heldExample(held.examples[2]), { title: 'Salt Road, with 1 episode', fate: 'would be removed' })
  assert.equal(letThrough({ name: 'Films' }), 'Films is being scanned again, and its changes let through')
  assert.equal(heldChanged, 'What the scan would change is not what was shown any more. Look at it again.')
  assert.equal(removing({ kind: 'shows', items: 41 }), "Its 41 series and everyone's progress in them are removed from Runnel. The files stay on disk.")
  // Where a folder is taken out, the page says that it goes at once, not
  // after the 30 days of what a scan finds missing, and that a folder
  // which only moved is moved.
  assert.match(removingFolder, /at once/)
  assert.match(removingFolder, /not kept for 30 days/)
  assert.match(removingFolder, /moved, not removed/)
  // And that what was built from a folder follows its files to another,
  // once a scan has found them there.
  assert.match(emptiedFolder, /scan that library before you remove this one/)
  assert.match(emptiedFolder, /follows its files, with everyone's progress/)
  assert.match(emptiedFolder, /is removed/)
  assert.match(addedToo, /save the new folder first/)
  assert.match(movingFolder, /keeps what was built from it/)
  assert.equal(movedLine({ path: '/media/films', to: '/mnt/disk2/films' }), '/mnt/disk2/films · was /media/films')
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
  const { role, devices, waiting, lastAdmin, libraryAccess, libraryPayload } = await import('./peopleadmin.ts')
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
  assert.equal(libraryAccess({ is_admin: true, libraries: null }, 4), 'All')
  assert.equal(libraryAccess({ is_admin: true, libraries: [1] }, 4), 'All')
  assert.equal(libraryAccess({ is_admin: false, libraries: null }, 4), 'All')
  assert.equal(libraryAccess({ is_admin: false, libraries: [1, 3] }, 4), '2 of 4')
  assert.equal(libraryAccess({ is_admin: false, libraries: [] }, 4), '0 of 4')
  assert.equal(libraryPayload(true, [1, 2]), null)
  assert.deepEqual(libraryPayload(false, [3, 1, 3]), [1, 3])
  assert.deepEqual(libraryPayload(false, []), [])
})

test('review and match as an admin reads it', async () => {
  const { why, pill, kindName, sample, mapped, offset, score, showNumbering, notListed, unlistedLine } = await import('./reviewadmin.ts')
  assert.equal(why({ reason: 'no_results', candidates: 0 }), 'No results')
  assert.equal(why({ reason: 'low_score', candidates: 2, best: 0.86 }), '2 candidates, best 0.86')
  assert.equal(why({ reason: 'too_close', candidates: 2, best: 0.9, second: 0.9 }), '2 candidates too close to tell apart, 0.90 and 0.90')
  assert.equal(why({ reason: 'unmapped', files: 3 }), "3 files do not map to TMDB's episodes")
  assert.equal(why({ reason: 'unlisted', episodes: 2 }), '2 episodes that TMDB does not list')
  assert.equal(why({ reason: 'unlisted', episodes: 1 }), '1 episode that TMDB does not list')
  assert.ok(notListed({ reason: 'unlisted', episodes: 1 }) && notListed({ reason: 'unmapped', files: 1 }) && !notListed({ reason: 'stray', stray: true }))
  assert.deepEqual(unlistedLine({ season: 1, episode: 13, episode_end: null, path: '/m/Salt Road/Season 01/Salt Road - S01E13.mkv' }), {
    number: 'S1 E13',
    file: 'Salt Road - S01E13.mkv',
  })
  assert.equal(unlistedLine({ season: 2, episode: 13, episode_end: 14, path: '/m/a.mkv' }).number, 'S2 E13–14')
  assert.equal(why({ reason: 'unnumbered' }), 'An episode without a number')
  assert.equal(why({ reason: 'stray', stray: true }), 'Its folder has no year and no season folder, so it was read as a title of its own')
  assert.equal(why({ reason: 'no_results', candidates: 0, stray: true }), 'No results. Its folder has no year and no season folder, so it was read as a title of its own')
  const same_as = { id: 30, title: 'Harbor Lantern', path: '/media/shows/Harbor Lantern (2021)' }
  assert.equal(why({ reason: 'same_series', same_as }), 'Matched as the same series as Harbor Lantern')
  assert.equal(why({ reason: 'unmapped', files: 1, same_as }), "1 file does not map to TMDB's episodes. Matched as the same series as Harbor Lantern")
  assert.deepEqual(pill('unmatched'), { label: 'Unmatched', tone: 'error' })
  assert.deepEqual(pill('review'), { label: 'Not sure', tone: 'warn' })
  assert.equal(kindName('movie'), 'Film')
  assert.equal(score(1), '1.00')
  assert.equal(sample({ n: 1, file: 'a', season: 1, episode: 1, title: 'The Long Swim' }), 'File 1 → S1 E1 · The Long Swim')
  assert.equal(sample({ n: 113, file: 'a', season: null, episode: null, title: null }), 'File 113 → does not map')
  assert.equal(mapped({ files: 112, mapped: 112, unmapped: 0 }), '112 files, all of them map')
  assert.equal(mapped({ files: 112, mapped: 100, unmapped: 12 }), '112 files: 100 map, 12 do not')
  assert.equal(offset('', 100), 0)
  assert.equal(offset('-2', 100), -2)
  assert.equal(offset('-100', 100), -100)
  for (const bad of ['two', '1.5', '101', '-101']) assert.ok(Number.isNaN(offset(bad, 100)), bad)
  assert.equal(showNumbering(false, null), false)
  assert.equal(showNumbering(false, { unmapped: 0 }), false)
  assert.equal(showNumbering(false, { unmapped: 1 }), true)
  assert.equal(showNumbering(true, null), true)
  assert.equal(showNumbering(true, { unmapped: 0 }), true)
})

test('a match as its dialog begins from it', async () => {
  const { choiceOf, handMade, numbered } = await import('./reviewadmin.ts')
  const none = { numbering: null, season_offset: 0, episode_offset: 0, anime_lists: null }
  const m = { provider: 'tmdb' as const, value: '700', title: 'Salt Road', year: 2010, poster: null }
  assert.deepEqual(choiceOf(m), { id: '700', title: 'Salt Road', year: 2010, poster: null })
  assert.equal(choiceOf({ ...m, provider: 'none', value: null }), null)
  assert.equal(choiceOf({ ...m, provider: null, value: null }), null)
  const hand = { match: { state: 'manual' as const, confidence: null }, provider: 'tmdb' as const, value: '700', numbering: 'absolute' as const, season_offset: 1, episode_offset: -2 }
  assert.deepEqual(handMade(hand), { provider: 'tmdb', value: '700', numbering: 'absolute', season_offset: 1, episode_offset: -2 })
  assert.equal(handMade({ ...hand, numbering: null })?.numbering, '')
  assert.equal(handMade({ ...hand, match: { state: 'matched', confidence: 0.9 } }), null)
  assert.equal(handMade({ ...hand, provider: null, value: null }), null)
  assert.equal(handMade(null), null)
  assert.equal(numbered(none), 'Numbered as the names say')
  assert.equal(numbered({ ...none, numbering: 'seasons', episode_offset: 12 }), 'Numbered by season, episode offset 12')
  assert.equal(numbered({ ...none, numbering: 'absolute', season_offset: 1, episode_offset: -2 }), 'Numbered in one running count, season offset 1, episode offset -2')
  assert.equal(numbered({ ...none, anime_lists: { season_offset: 1, episode_offset: 12 } }), 'Numbered by Anime-Lists, season offset 1, episode offset 12')
})

test('an import from Jellyfin as an admin reads it', async () => {
  const { firstMapping, users, paths, pathProblem, share, statesLine, leftOut, typeName } = await import('./importadmin.ts')
  assert.deepEqual(firstMapping(['Ada', 'Sam'], ['ada', 'noor']), { Ada: 'ada', Sam: '' })
  assert.deepEqual(users({ Ada: 'ada', Sam: '' }), { Ada: 'ada' })
  assert.deepEqual(paths([{ from: ' /media ', to: '/srv/media' }, { from: '', to: '' }]), [{ from: '/media', to: '/srv/media' }])
  assert.equal(pathProblem({ from: '', to: '' }), '')
  assert.equal(pathProblem({ from: '/media', to: '' }), 'Fill in both, or neither.')
  assert.equal(pathProblem({ from: 'media', to: '/srv' }), 'Both are absolute paths, starting with /.')
  assert.equal(share({ joined: 10480, not_joined: 11 }), '99% of 10,491')
  assert.equal(statesLine({ ada: 5120, noor: 2210 }), 'ada 5,120 · noor 2,210')
  assert.equal(statesLine({}), 'Nobody mapped')
  assert.equal(leftOut(0), '')
  assert.equal(leftOut(undefined), '')
  assert.match(leftOut(null), /^Jellyfin could not count the favourites that were left out: /)
  assert.match(leftOut(1), /^1 favourite was left out: /)
  assert.match(leftOut(1200), /^1,200 favourites were left out: /)
  assert.equal(typeName('episode'), 'Episode')
})

test('playback and about as an admin reads them', async () => {
  const s = await import('./serveradmin.ts')
  const hevc = { v: 'hevc' as const, depth: 10, how: 'hardware' as const, encoder: 'hevc_vaapi', works: true, error: null }
  assert.equal(s.target(hevc), 'HEVC, 10-bit')
  assert.equal(s.encoderHow(hevc), 'Hardware (VAAPI)')
  // VP9 and AV1 have a row for each depth, so their depth is said; H.264 has one.
  const h264 = { v: 'h264' as const, depth: 8, how: 'software' as const, encoder: 'libx264', works: true, error: null }
  assert.equal(s.target(h264), 'H.264')
  assert.equal(s.target({ ...hevc, v: 'vp9', encoder: 'libvpx-vp9' }), 'VP9, 10-bit')
  assert.equal(s.target({ ...h264, v: 'av1', encoder: 'libsvtav1' }), 'AV1, 8-bit')
  assert.deepEqual((['hevc', 'h264', 'vp9', 'av1'] as const).map(s.codecName), ['HEVC', 'H.264', 'VP9', 'AV1'])
  assert.equal(s.encoderHow({ ...hevc, how: 'software', encoder: 'libx265' }), 'Software')
  const l = s.limits({ slots: 1, slots_auto: false, warmups: 1, child_memory: 1_073_741_824 })
  assert.deepEqual(l.map((x) => x.value), ['1', '1', '1,024 MB'])
  const auto = s.limits({ slots: 16, slots_auto: true, warmups: 1, child_memory: 1_073_741_824 })
  assert.equal(auto[0].value, 'Up to 16')
  assert.match(auto[0].line, /keeps up with/)
  assert.match(auto[0].line, /a proposal/)
  assert.match(auto[0].line, /10 seconds of one starting/)
  assert.equal(s.howPlayed({ mode: 'direct', warmed: false }), 'As it is')
  assert.equal(s.howPlayed({ mode: 'transcode', warmed: true }), 'Re-encoded, warm')
  assert.equal(s.howPlayed({ mode: 'transcode', warmed: false }), 'Re-encoded, cold')
  assert.equal(s.howPlayed({ mode: 'remux', warmed: false }), 'Video copied')
  assert.equal(s.ms(140), '140 ms')
  assert.equal(s.ms(1240), '1.2 s')
  assert.equal(s.ms(null), '–')
  assert.equal(s.median([3, null, 1, 2]), 2)
  assert.equal(s.median([4, 1, 2, 3]), 2.5)
  assert.equal(s.median([null]), null)
  const now = new Date(2026, 11, 3, 18, 0).getTime()
  const row = (at: number, total: number | null, first: number | null) => ({
    id: 1, at, user: { id: 1, name: 'ada' }, device: 'Den TV', client: 'runnel-androidtv/1.0.0', item_id: 1, title: 'A',
    mode: 'transcode', warmed: true, server_first_byte_ms: first, client_loaded_ms: null, client_playing_ms: total,
    decoder: null, hardware: null, dropped_frames: null, encoder: null, outcome: 'played', reason: null, error: null, tried: [],
  })
  const rows = [row(now - 3_600_000, 600, 100), row(now - 7_200_000, 800, 200), row(now - 86_400_000, 5000, 4000)]
  assert.equal(s.today(rows, now).length, 2)
  assert.equal(s.medians(rows, now), "Today, 2 starts. Medians: 700 ms from Play to the picture, the server's first byte in 150 ms.")
  // What went wrong is no start: it is in neither the count nor the medians.
  const failed = { ...row(now - 60_000, 9000, 9000), outcome: 'died', reason: 'failed' }
  assert.equal(s.medians([failed, ...rows], now), "Today, 2 starts. Medians: 700 ms from Play to the picture, the server's first byte in 150 ms.")
  assert.equal(s.medians([failed], now), 'Nothing started today.')
  assert.equal(s.medians([], now), 'Nothing started today.')
  assert.equal(s.who(rows[0]), 'ada · Den TV')
  assert.equal(s.who({ user: null, device: null, client: 'runnel-web/1' }), 'Someone removed · runnel-web/1')
  const key = { set: true, hint: 'c41f', ok: true, checked_at: now - 60_000, locked: false }
  assert.equal(s.keyLine(key, now), 'TMDB · ends in c41f · checked today')
  assert.equal(s.keyLine({ ...key, ok: false }, now), 'TMDB · ends in c41f · TMDB refused it when asked today')
  assert.equal(s.keyLine({ ...key, hint: null, checked_at: null, ok: null }, now), 'TMDB · a key is set · not used yet')
  assert.equal(s.keyLine({ set: false, hint: null, ok: null, checked_at: null, locked: false }, now), 'No key: titles come from the files’ names.')
  const f = { name: 'a.jsonl', url: 'https://example.org/a', source: 'https://example.org', licence: null, every_days: 7, version: '2026-48', entries: 38214, fetched_at: now - 60_000, error: null }
  assert.equal(s.animeLine(f, now), 'Version 2026-48 · 38,214 entries · read today')
  assert.equal(s.animeLine({ ...f, version: null, fetched_at: null }, now), 'Not downloaded yet')
  assert.equal(s.every(1), 'At most once a day')
  assert.equal(s.every(7), 'At most once every 7 days')
  assert.equal(s.sourcePlace('https://github.com/example/project/'), 'github.com/example/project')
  assert.equal(s.sourcePlace('not a url'), 'not a url')
})

test('a newer release in words', async () => {
  const { updateLine } = await import('./serveradmin.ts')
  const now = new Date(2026, 11, 3, 18, 0).getTime()
  const u = { check: true, current: 'v0.4.0', newest: 'v0.5.0', newer: true, url: 'https://github.com/gureetk/runnel/releases/tag/v0.5.0', checked_at: now - 60_000, error: null, install: 'service' as const }
  assert.equal(updateLine(u, now), 'v0.5.0 is out · checked today')
  assert.equal(updateLine({ ...u, newest: 'v0.4.0', newer: false }, now), 'Up to date · checked today')
  assert.equal(updateLine({ ...u, current: 'dev', newer: null }, now), 'This build is not a release. The newest is v0.5.0 · checked today')
  assert.equal(updateLine({ ...u, checked_at: null, newer: null, newest: null }, now), 'Not checked yet: the server asks GitHub five minutes after it starts.')
  assert.equal(updateLine({ ...u, checked_at: null, newer: null, newest: null, error: 'GitHub answered HTTP 500' }, now), 'Not checked yet: GitHub answered HTTP 500.')
  assert.equal(updateLine({ ...u, check: false }, now), 'The check for a newer release is off: RUNNEL_UPDATE_CHECK=off.')
})

test('how to update, as the server was installed', async () => {
  const { howToUpdate, sentence } = await import('./serveradmin.ts')
  assert.equal(sentence(howToUpdate('service')), 'To update, run deploy/install.sh again, as when Runnel was installed. The server never replaces itself.')
  assert.equal(
    sentence(howToUpdate('container', 'v0.4.0', 'v0.5.0')),
    "To update, start the container again from the newer image: with Runnel's compose file, docker compose pull, then docker compose up -d. Where the file .env beside it names a release, set RUNNEL_VERSION=v0.5.0 there first. The server never replaces itself.",
  )
  assert.deepEqual(howToUpdate('container', 'v0.4.0', 'v0.5.0').flatMap((p) => ('code' in p ? [p.code] : [])), ['docker compose pull', 'docker compose up -d', 'RUNNEL_VERSION=v0.5.0'])
  assert.deepEqual(howToUpdate('service').flatMap((p) => ('code' in p ? [p.code] : [])), ['deploy/install.sh'])
  assert.equal(sentence(howToUpdate('service', 'v0.4.0')), 'To update, run deploy/install.sh again, as when Runnel was installed. The server never replaces itself.')
})

test('a server on a pre-release is updated with --pre (D66)', async () => {
  const { howToUpdate, isPrerelease, sentence } = await import('./serveradmin.ts')
  const pre = howToUpdate('service', 'v0.4.0-rc.1')
  assert.equal(
    sentence(pre),
    'To update, run deploy/install.sh --pre again, as when Runnel was installed. This server runs a pre-release, and the script takes full releases only unless it is given --pre. The server never replaces itself.',
  )
  assert.deepEqual(pre.flatMap((p) => ('code' in p ? [p.code] : [])), ['deploy/install.sh --pre', '--pre'])
  // Only the version says so: a full release, a build from source, and a hyphen in build metadata do not.
  assert.equal(isPrerelease('v0.4.0-rc.1'), true)
  assert.equal(isPrerelease('v0.4.0-rc.1+build-7'), true)
  assert.equal(isPrerelease('0.4.0-rc.1'), true)
  assert.equal(isPrerelease('v0.4.0'), false)
  assert.equal(isPrerelease('v0.4.0+build-7'), false)
  assert.equal(isPrerelease('dev'), false)
  assert.equal(isPrerelease(''), false)
  // A container on a pre-release names its tag, so pulling alone fetches the
  // same image again: the tag is changed.
  const image = howToUpdate('container', 'v0.4.0-rc.1', 'v0.4.0-rc.2')
  assert.equal(
    sentence(image),
    "To update, start the container again from the newer image: with Runnel's compose file, set RUNNEL_VERSION=v0.4.0-rc.2 in the file .env beside it, then docker compose up -d. The server never replaces itself.",
  )
  assert.deepEqual(image.flatMap((p) => ('code' in p ? [p.code] : [])), ['RUNNEL_VERSION=v0.4.0-rc.2', 'docker compose up -d'])
})

test('the anime profile of a library, for every kind that is looked up', async () => {
  const { animeLine, canBeAnime, profileChange, profileOf } = await import('./libraryadmin.ts')
  // Films can have it, as shows and mixed libraries do; home videos match nothing.
  assert.deepEqual((['movies', 'shows', 'mixed', 'videos'] as const).map(canBeAnime), [true, true, true, false])
  assert.equal(profileOf('movies', true), 'anime')
  assert.equal(profileOf('movies', false), 'default')
  assert.equal(profileOf('shows', true), 'anime')
  assert.equal(profileOf('mixed', true), 'anime')
  // The switch of a library that became home videos in the dialog does not count.
  assert.equal(profileOf('videos', true), 'default')
  // A library that is made sends its profile, whichever it is.
  assert.equal(profileChange(undefined, 'movies', true), 'anime')
  assert.equal(profileChange(undefined, 'movies', false), 'default')
  // A Films library with the anime profile, saved as it is or with another
  // name, folder or kind, sends no profile: it is not reset.
  assert.equal(profileChange('anime', 'movies', true), undefined)
  assert.equal(profileChange('anime', 'mixed', true), undefined)
  assert.equal(profileChange('default', 'movies', false), undefined)
  // The switch moved it, so the new profile is sent.
  assert.equal(profileChange('anime', 'movies', false), 'default')
  assert.equal(profileChange('default', 'movies', true), 'anime')
  // What the switch says, in the neighbouring words: a film for Films, a folder for the others.
  assert.equal(animeLine('movies', true), 'Each film is matched through the anime lists first, then by TMDB.')
  assert.equal(animeLine('shows', true), 'Each folder is matched through the anime lists first, then by TMDB.')
  assert.equal(animeLine('mixed', true), 'Each folder is matched through the anime lists first, then by TMDB.')
  assert.equal(animeLine('movies', false), 'The anime lists are off: until an admin turns them on in About, each film is matched by TMDB alone.')
  assert.equal(animeLine('shows', false), 'The anime lists are off: until an admin turns them on in About, each folder is matched by TMDB alone.')
  assert.equal(animeLine('movies', false, true), 'The anime lists are off: until they are turned on below, each film is matched by TMDB alone.')
  assert.equal(animeLine('shows', false, true), 'The anime lists are off: until they are turned on below, each folder is matched by TMDB alone.')
})

test('the arrows of the folder browser pass over folders that cannot be read', async () => {
  const { nextFolder } = await import('./libraryadmin.ts')
  const folders = [false, true, false, false, true, false].map((readable) => ({ readable }))
  assert.equal(nextFolder(folders, 0, 1), 1)
  assert.equal(nextFolder(folders, 2, 1), 4)
  assert.equal(nextFolder(folders, 5, -1), 4)
  assert.equal(nextFolder(folders, 3, -1), 1)
  assert.equal(nextFolder(folders, 5, 1), -1)
  assert.equal(nextFolder(folders, 0, -1), -1)
  assert.equal(nextFolder(folders, -1, -1), -1)
  assert.equal(nextFolder([], 0, 1), -1)
})

test('a value this page does not know reads plainly (D61)', async () => {
  const { items, kindName } = await import('./libraryadmin.ts')
  const { taskState } = await import('./admin.ts')
  assert.equal(items({ kind: 'music' as 'movies', items: 2 }), '2 items')
  assert.equal(kindName('music' as 'movies'), 'Library')
  assert.deepEqual(taskState('cancelled' as 'failed'), { label: 'Waiting', tone: 'plain' })
})

test("today's starts, on the days the clocks change", async () => {
  const { today } = await import('./serveradmin.ts')
  const was = process.env.TZ
  process.env.TZ = 'Europe/Paris'
  try {
    // 29 March 2026 has 23 hours there, and 25 October 2026 has 25.
    const rows = (at: Date) => [{ at: at.getTime() } as Parameters<typeof today>[0][number]]
    assert.equal(today(rows(new Date(2026, 2, 30, 0, 30)), new Date(2026, 2, 29, 12).getTime()).length, 0)
    assert.equal(today(rows(new Date(2026, 9, 25, 23, 30)), new Date(2026, 9, 25, 12).getTime()).length, 1)
  } finally {
    if (was === undefined) delete process.env.TZ
    else process.env.TZ = was
  }
})

test('what went wrong with a playback', async () => {
  const { wrong, said } = await import('./serveradmin.ts')
  const vaapi = { decode: 'hardware', encoder: 'hevc_vaapi', error: 'No usable encoding profile found.' }
  assert.equal(wrong({ outcome: 'played', reason: null, tried: [] }), null)
  assert.deepEqual(wrong({ outcome: 'played', reason: null, tried: [vaapi] }), { label: '', tone: 'warn', why: 'After another encoder failed' })
  assert.deepEqual(wrong({ outcome: 'fell_back', reason: null, tried: [vaapi] }), { label: '', tone: 'warn', why: 'After another encoder failed' })
  assert.deepEqual(wrong({ outcome: 'busy', reason: 'slots', tried: [] }), { label: 'Refused', tone: 'warn', why: 'Every slot was in use' })
  assert.equal(wrong({ outcome: 'busy', reason: 'a reason from a newer server', tried: [] })?.why, 'The server was busy')
  assert.deepEqual(wrong({ outcome: 'start_failed', reason: 'encode_failed', tried: [vaapi] }), { label: 'Did not start', tone: 'error', why: 'ffmpeg failed' })
  assert.equal(wrong({ outcome: 'died', reason: 'memory', tried: [] })?.why, 'ffmpeg took too much memory')
  assert.equal(wrong({ outcome: 'an outcome from a newer server', reason: null, tried: [] })?.label, 'Something went wrong')
  assert.deepEqual(said({ tried: [vaapi, { encoder: 'copy', error: 'x' }], error: 'signal: killed' }), [
    { title: 'hevc_vaapi, decoding in hardware', text: 'No usable encoding profile found.' },
    { title: 'copy', text: 'x' },
    { title: 'What ffmpeg said', text: 'signal: killed' },
  ])
})
