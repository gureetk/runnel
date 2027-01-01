// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { bySeries, choiceLine, choiceOf, clientName, deviceLine, languageOptions, lastUsed, rememberedFor, seasonName, subLine, withChange } from './settings.ts'
import type { Prefs } from './api.ts'

test('a client is named as a person reads it', () => {
  assert.equal(clientName('runnel-androidtv/1.0.0'), 'Runnel for Android TV 1.0.0')
  assert.equal(clientName('runnel-web/0.5.0'), 'Runnel in a browser 0.5.0')
  assert.equal(clientName('runnel-ios'), 'Runnel for iOS')
  assert.equal(clientName('kodi-thing/2'), 'kodi-thing/2')
})

test('when a device was last used, roughly', () => {
  const now = new Date(2026, 10, 20, 15, 0).getTime()
  assert.equal(lastUsed(now - 5 * 60_000, now), 'Now')
  assert.equal(lastUsed(now - 25 * 60_000, now), '25 min ago')
  assert.equal(lastUsed(now - 2 * 3_600_000, now), '2 h ago')
  assert.equal(lastUsed(new Date(2026, 10, 19, 23, 0).getTime(), now), 'Yesterday')
  assert.equal(lastUsed(new Date(2026, 9, 12, 9, 0).getTime(), now), '12 Oct 2026')
  assert.equal(lastUsed(null, now), 'Not yet')
})

test('languages: the default first, then by name, keeping one not listed', () => {
  const o = languageOptions('xho')
  assert.deepEqual(o[0], { value: '', label: "The file's default" })
  assert.ok(o.some((x) => x.value === 'xho'))
  const names = o.slice(1).map((x) => x.label)
  assert.deepEqual(names, [...names].sort((a, b) => a.localeCompare(b, 'en')))
  assert.equal(o.find((x) => x.value === 'jpn')?.label, 'Japanese')
})

test('subtitles and a series choice in words', () => {
  assert.equal(subLine('auto', 'eng'), "Automatic: when the audio isn't English")
  assert.equal(subLine('off', 'eng'), 'Off')
  assert.equal(subLine('signs' as 'off', 'eng'), 'Another choice')
  assert.equal(choiceLine({ audio_lang: 'jpn', sub_lang: 'eng', sub_mode: 'on' }), 'Japanese audio · English subtitles')
  assert.equal(choiceLine({ audio_lang: 'eng', sub_lang: null, sub_mode: 'off' }), 'English audio · subtitles off')
  assert.equal(choiceLine({ audio_lang: null, audio_title: 'Dub', sub_lang: 'und', sub_title: 'Signs', sub_mode: 'on' }), '“Dub” audio · “Signs” subtitles')
})

test('a device let in to browse and play only says so', () => {
  assert.equal(deviceLine('runnel-web/0.5.0', 'full'), 'Runnel in a browser 0.5.0')
  assert.equal(deviceLine('runnel-androidtv/1.0.0', 'playback'), 'Runnel for Android TV 1.0.0 · Browse and play only')
  assert.equal(deviceLine('', 'playback'), 'Browse and play only')
  // A scope this page does not know, and none, are read as the smaller one.
  assert.equal(deviceLine('kodi-thing/2', 'guest'), 'kodi-thing/2 · Browse and play only')
  assert.equal(deviceLine('kodi-thing/2', undefined), 'kodi-thing/2 · Browse and play only')
  // Whoever its person is.
  assert.equal(deviceLine('runnel-androidtv/1.0.0', 'playback', true), 'Runnel for Android TV 1.0.0 · Browse and play only')
})

test("an admin's device with a full token says that it can manage the server", () => {
  assert.equal(deviceLine('runnel-androidtv/1.0.0', 'full', true), 'Runnel for Android TV 1.0.0 · Can manage the server')
  assert.equal(deviceLine('', 'full', true), 'Can manage the server')
  // Nothing of the server is anyone else's to manage.
  assert.equal(deviceLine('runnel-androidtv/1.0.0', 'full', false), 'Runnel for Android TV 1.0.0')
  assert.equal(deviceLine('runnel-androidtv/1.0.0', 'full'), 'Runnel for Android TV 1.0.0')
  assert.equal(deviceLine('', 'full'), '')
})

const chosen: Prefs = {
  audio_lang: 'jpn',
  audio_title: 'FLAC 2.0',
  audio_channels: 2,
  sub_lang: 'eng',
  sub_title: 'Signs & Songs',
  sub_forced: false,
  sub_mode: 'on',
}

test('Undo sends a series choice back whole, and a choice of languages as it was', () => {
  const series = { ...chosen, series_id: 377, title: 'Harbor Lantern' }
  assert.deepEqual(choiceOf(series), chosen)
  // A server without the fields sends none: the call has them null, not left out.
  assert.deepEqual(choiceOf({ audio_lang: 'eng', sub_lang: null, sub_mode: 'off' }), {
    audio_lang: 'eng',
    audio_title: null,
    audio_channels: null,
    sub_lang: null,
    sub_title: null,
    sub_forced: null,
    sub_mode: 'off',
  })
})

test('a language changed on a settings page drops what went with the track before it', () => {
  // The mode alone changes nothing about the tracks.
  assert.deepEqual(withChange(chosen, { sub_mode: 'forced' }), { ...chosen, sub_mode: 'forced' })
  // The same language again keeps them.
  assert.deepEqual(withChange(chosen, { sub_lang: 'eng' }), chosen)
  // Another subtitle language drops the subtitle track's title and flag, not the audio's.
  assert.deepEqual(withChange(chosen, { sub_lang: 'fre' }), { ...chosen, sub_lang: 'fre', sub_title: null, sub_forced: null })
  // Another audio language drops the audio track's title and channels, and not the subtitles'.
  assert.deepEqual(withChange(chosen, { audio_lang: null }), { ...chosen, audio_lang: null, audio_title: null, audio_channels: null })
})

test('a choice says what it names, and leaves the rest to the level behind it', () => {
  const none = { audio_lang: null, sub_lang: null, sub_mode: 'on' as const }
  assert.equal(choiceLine({ ...none, sub_lang: 'eng' }), 'English subtitles')
  assert.equal(choiceLine({ ...none, audio_lang: 'jpn' }), 'Japanese audio')
  assert.equal(choiceLine({ ...none, sub_mode: 'off' }), 'Subtitles off')
  assert.equal(choiceLine({ ...none, sub_mode: 'forced' }), 'Forced subtitles only')
  assert.equal(choiceLine({ ...none, audio_lang: 'eng', sub_mode: 'auto', sub_lang: 'eng' }), 'English audio · English subtitles when the audio is another language')
  assert.equal(choiceLine({ ...none, audio_channels: 2, sub_forced: false }), 'Audio with no language · subtitles with no language')
  assert.equal(choiceLine(none), 'No language chosen')
})

test('seasons stand under their series, and the specials of a series without a choice too', () => {
  const series = [{ ...chosen, series_id: 377, title: 'Paper Lantern' }]
  const season = (season_id: number, series_id: number, series_title: string, season: number) => ({ ...chosen, season_id, series_id, series_title, season, title: '' })
  const seasons = [season(379, 377, 'Paper Lantern', 2), season(380, 377, 'Paper Lantern', 0), season(501, 500, 'Harbor Lantern', 0)]
  assert.deepEqual(
    bySeries(series, seasons).map((s) => [s.title, !!s.own, s.seasons.map((x) => x.season_id)]),
    [['Harbor Lantern', false, [501]], ['Paper Lantern', true, [379, 380]]],
  )
  assert.deepEqual([seasonName(seasons[0]), seasonName(seasons[1]), seasonName({ season: 3, title: 'The Long Winter' })], ['Season 2', 'Specials', 'The Long Winter'])
})

test('a menu of tracks says what a pick is kept for', () => {
  const e = { season: 2, series_title: 'Harbor Lantern', prefs_fallback: [] }
  assert.match(rememberedFor(e), /^Remembered for season 2 of Harbor Lantern, and/)
  assert.equal(rememberedFor({ ...e, season: 0 }), 'Remembered for the specials of Harbor Lantern.')
  // A server from before the levels keeps it for the series.
  assert.equal(rememberedFor({ season: 2, series_title: 'Harbor Lantern' }), 'Remembered for every episode of Harbor Lantern.')
})
