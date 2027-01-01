// SPDX-License-Identifier: GPL-3.0-or-later
// The words of Settings (docs/18-web-interface.md, section 5, Settings):
// devices as a person reads them, and languages and subtitles as choices.
// Pure, so that it is tested without a browser.
import { language } from './facts.ts'
import type { Prefs, SeasonPrefs, SeriesPrefs } from './api.ts'

// The pages in Settings, by the part of their address after /settings.
export const settingsPages = ['account', 'languages', 'subtitles', 'playback', 'appearance', 'pair', 'about'] as const
export type SettingsPage = (typeof settingsPages)[number]
export const settingsNames: Record<SettingsPage, string> = {
  account: 'Account',
  languages: 'Languages',
  subtitles: 'Subtitle appearance',
  playback: 'Playback',
  appearance: 'Appearance',
  pair: 'Let a device sign in',
  about: 'About',
}

// Runnel's own clients by the name they sign in with (docs/04-api.md,
// section 3.2). Another client is shown as it names itself.
const clients: Record<string, string> = {
  'runnel-web': 'Runnel in a browser',
  'runnel-androidtv': 'Runnel for Android TV',
  'runnel-android': 'Runnel for Android',
  'runnel-ios': 'Runnel for iOS',
  'runnel-desktop': 'Runnel for desktop',
}

// clientName is "Runnel for Android TV 1.0.0" for "runnel-androidtv/1.0.0".
export function clientName(client: string): string {
  const slash = client.indexOf('/')
  const name = slash < 0 ? client : client.slice(0, slash)
  const version = slash < 0 ? '' : client.slice(slash + 1)
  const known = clients[name]
  if (!known) return client
  return version ? `${known} ${version}` : known
}

// deviceLine is the line under a device's name: its client, and what its
// token may do where that is worth a look (docs/04-api.md, section 3.2;
// D62). A device that was let in to browse and to watch only says so. An
// admin's device with a full token says that it can manage the server:
// every token made before tokens had a scope is full, a shared TV's too,
// and this is what points an admin at it. Only 'full' is full: a scope
// this page does not know is read as the smaller one.
export function deviceLine(client: string, scope: string | undefined, admin = false): string {
  const name = clientName(client)
  const may = scope !== 'full' ? 'Browse and play only' : admin ? 'Can manage the server' : ''
  return name && may ? `${name} · ${may}` : name || may
}

// shortDate is "3 Nov 2026".
export function shortDate(at: number): string {
  return new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
}

// lastUsed says roughly when a device was last used. The server writes it
// at most every ten minutes (P7), so anything nearer is "Now".
export function lastUsed(at: number | null | undefined, now: number = Date.now()): string {
  if (!at) return 'Not yet'
  const min = Math.floor((now - at) / 60_000)
  if (min < 10) return 'Now'
  if (min < 60) return `${min} min ago`
  const start = (x: number) => {
    const d = new Date(x)
    return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  }
  const days = Math.round((start(now) - start(at)) / 86_400_000)
  if (days === 0) return `${Math.floor(min / 60)} h ago`
  if (days === 1) return 'Yesterday'
  return shortDate(at)
}

// The languages offered for audio and subtitles, as ISO 639-2 codes in
// their bibliographic form, as Matroska keeps them and the server keeps
// the languages of file names (internal/parse/languages.go).
export const languageCodes = [
  'ara', 'chi', 'cze', 'dan', 'dut', 'eng', 'fin', 'fre', 'ger', 'gre', 'heb', 'hin', 'hun', 'ind', 'ita',
  'jpn', 'kor', 'nor', 'pol', 'por', 'rum', 'rus', 'spa', 'swe', 'tha', 'tur', 'ukr', 'vie',
] as const

// languageName names a language for Settings; null is the file's own
// default track.
export function languageName(code: string | null): string {
  return code ? (language(code) ?? code) : "The file's default"
}

// languageOptions are the choices of a language menu, by name, with what no
// language means first and the current choice kept when it is not listed.
export function languageOptions(current: string | null, none = languageName(null)): { value: string; label: string }[] {
  const codes: string[] = [...languageCodes]
  if (current && !codes.includes(current)) codes.push(current)
  const named = codes.map((c) => ({ value: c, label: languageName(c) })).sort((a, b) => a.label.localeCompare(b.label, 'en'))
  return [{ value: '', label: none }, ...named]
}

export type SubMode = 'off' | 'forced' | 'auto' | 'on'

// subModes are the ways of showing subtitles (docs/04-api.md, section 2.2,
// prefs): auto shows them when the audio is not in the audio language.
export const subModes: readonly { value: SubMode; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'forced', label: 'Forced only' },
  { value: 'auto', label: 'Automatic' },
  { value: 'on', label: 'Always' },
]

// subLine is the line under Show subtitles: "Automatic: when the audio
// isn't English".
export function subLine(mode: SubMode, audio: string | null): string {
  switch (mode) {
    case 'off':
      return 'Off'
    case 'forced':
      return 'Forced only: lines in another language'
    case 'auto':
      return audio ? `Automatic: when the audio isn't ${languageName(audio)}` : "Automatic: when the audio isn't the file's default"
    case 'on':
      return 'Always'
    // A way of showing subtitles that a newer server has (D61).
    default:
      return 'Another choice'
  }
}

// choiceOf is a choice as the server takes it: all seven fields, none
// left out. A call replaces the whole choice (docs/04-api.md, section
// 7.8), so Undo sends back what a reset took, the tracks' titles and
// channels with it.
export function choiceOf(p: Prefs): Prefs {
  return {
    audio_lang: p.audio_lang,
    audio_title: p.audio_title ?? null,
    audio_channels: p.audio_channels ?? null,
    sub_lang: p.sub_lang,
    sub_title: p.sub_title ?? null,
    sub_forced: p.sub_forced ?? null,
    sub_mode: p.sub_mode,
  }
}

// withChange is a choice with one thing changed on a settings page. A
// title, a channel count and a forced flag belong to the track chosen in
// a language, so a language that is another drops what went with the
// one before: a page that picks a language knows no track.
export function withChange(p: Prefs, change: Partial<Prefs>): Prefs {
  const out = { ...choiceOf(p), ...change }
  if ('audio_lang' in change && change.audio_lang !== p.audio_lang) {
    out.audio_title = null
    out.audio_channels = null
  }
  if ('sub_lang' in change && change.sub_lang !== p.sub_lang) {
    out.sub_title = null
    out.sub_forced = null
  }
  return out
}

// choiceLine says a choice of a season, a series or a library: "Japanese
// audio · English subtitles", "English audio · subtitles off". What the
// choice does not name is left out: the level behind it says that.
export function choiceLine(p: Prefs): string {
  // A track that names no language is known by its title, where it has one.
  const named = (l: string | null, title: string | null | undefined, kind: string) =>
    l && l !== 'und' ? `${languageName(l)} ${kind}` : title ? `“${title}” ${kind}` : ''
  const audio = named(p.audio_lang, p.audio_title, 'audio') || (p.audio_lang || p.audio_channels ? 'audio with no language' : '')
  const lang = named(p.sub_lang, p.sub_title, 'subtitles') || (p.sub_lang || p.sub_forced != null ? 'subtitles with no language' : '')
  const subs =
    p.sub_mode === 'off' ? 'subtitles off'
    : p.sub_mode === 'forced' ? 'forced subtitles only'
    : lang && p.sub_mode === 'auto' ? `${lang} when the audio is another language`
    : lang
  const line = [audio, subs].filter(Boolean).join(' · ')
  return line ? line[0].toUpperCase() + line.slice(1) : 'No language chosen'
}

// seasonName is "Season 2", "Specials", or what the library calls it.
export function seasonName(s: { season?: number; title?: string }): string {
  return s.title || (s.season === 0 ? 'Specials' : `Season ${s.season}`)
}

// rememberedFor says under a menu of tracks what a pick in this episode is
// kept for (docs/04-api.md, section 7.8).
export function rememberedFor(e: { season?: number; series_title?: string; prefs_fallback?: unknown }): string {
  if (!e.prefs_fallback) return `Remembered for every episode of ${e.series_title}.`
  if (e.season === 0) return `Remembered for the specials of ${e.series_title}.`
  return `Remembered for season ${e.season} of ${e.series_title}, and for its seasons without a choice of their own.`
}

// SeriesChoices is a series with a choice of its own, or with a season that
// has one: the specials can have the only one.
export interface SeriesChoices {
  id: number
  title: string
  own: SeriesPrefs | null
  seasons: SeasonPrefs[]
}

// bySeries puts the seasons' choices under their series, by title.
export function bySeries(series: SeriesPrefs[], seasons: SeasonPrefs[]): SeriesChoices[] {
  const all = new Map<number, SeriesChoices>()
  for (const s of series) all.set(s.series_id, { id: s.series_id, title: s.title, own: s, seasons: [] })
  for (const s of seasons) {
    const at = all.get(s.series_id) ?? { id: s.series_id, title: s.series_title, own: null, seasons: [] }
    at.seasons.push(s)
    all.set(s.series_id, at)
  }
  return [...all.values()].sort((a, b) => a.title.localeCompare(b.title) || a.id - b.id)
}
