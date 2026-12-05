// SPDX-License-Identifier: GPL-3.0-or-later
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { clientName, deviceLine, languageOptions, lastUsed, seriesLine, subLine } from './settings.ts'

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
  assert.equal(seriesLine({ audio_lang: 'jpn', sub_lang: 'eng', sub_mode: 'on' }), 'Japanese audio · English subtitles')
  assert.equal(seriesLine({ audio_lang: 'eng', sub_lang: null, sub_mode: 'off' }), 'English audio · subtitles off')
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
