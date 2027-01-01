// SPDX-License-Identifier: GPL-3.0-or-later
// Which tracks a playback starts on (docs/10-clients.md, section 3, rule 5):
// the rule every client shares, so that the next episode comes on the same
// tracks. First which track one choice names, then which choice is used. Its cases are in internal/api/testdata/track_choice.json. Pure.

import type { Prefs } from '../api.ts'

export interface Track {
  lang?: string | null
  title?: string | null
  channels?: number | null
  default?: boolean
  forced?: boolean
  comment?: boolean
}

export interface Choice {
  lang?: string | null
  title?: string | null
  channels?: number | null
  forced?: boolean | null
  // forced_only is true when sub_mode is forced.
  forced_only?: boolean
}

// lang is a track's language as the rule compares it: a track that names
// none, or says "und", has the empty one.
export function lang(l: string | null | undefined): string {
  return !l || l === 'und' ? '' : l
}

const fold = (s: string | null | undefined) => (s ?? '').trim().toLowerCase()
const words = (s: string | null | undefined) => new Set(fold(s).match(/[\p{L}\p{N}]+/gu) ?? [])

// chooseTrack is the index of the track the choice names among tracks, or
// null when it names none: the next level is then asked.
export function chooseTrack(kind: 'audio' | 'subtitle', tracks: Track[], choice: Choice): number | null {
  const recorded = kind === 'audio' ? !!choice.title || choice.channels != null : !!choice.title || choice.forced != null
  if (!choice.lang && !recorded) return null
  const want = lang(choice.lang)
  let left = tracks.map((_, i) => i).filter((i) => lang(tracks[i].lang) === want && !tracks[i].comment)
  if (!left.length) return null

  const title = fold(choice.title)
  if (title) {
    const exact = left.filter((i) => fold(tracks[i].title) === title)
    if (exact.length) left = exact
    else {
      const asked = words(title)
      const shared = (i: number) => [...words(tracks[i].title)].filter((w) => asked.has(w)).length
      const most = Math.max(...left.map(shared))
      if (most > 0) left = left.filter((i) => shared(i) === most)
    }
  }
  if (kind === 'audio') {
    if (choice.channels != null) {
      const same = left.filter((i) => tracks[i].channels === choice.channels)
      if (same.length) left = same
    }
  } else {
    const forced = choice.forced ?? choice.forced_only ?? false
    const same = left.filter((i) => !!tracks[i].forced === forced)
    if (same.length) left = same
  }
  return left[0]
}

// A level's choice (D110): the season's, the series', the library's default
// or the general one. A list of them goes from the most specific to the
// general default.
export type Level = Prefs

// namesAudio and namesSubtitle say that a level names a track at all: by a
// language, or by what a track that names no language looked like.
const namesAudio = (l: Level) => !!l.audio_lang || !!l.audio_title || l.audio_channels != null
const namesSubtitle = (l: Level) => !!l.sub_lang || !!l.sub_title || l.sub_forced != null

// defaultAudio is the file's default audio track, which is never a
// commentary where there is another.
function defaultAudio(tracks: Track[]): number | null {
  const i = tracks.findIndex((t) => t.default && !t.comment)
  if (i >= 0) return i
  const other = tracks.findIndex((t) => !t.comment)
  return other >= 0 ? other : tracks.length ? 0 : null
}

// defaultSubtitle is the file's default subtitle track.
function defaultSubtitle(tracks: Track[]): number | null {
  const i = tracks.findIndex((t) => t.default && !t.comment)
  if (i >= 0) return i
  const other = tracks.findIndex((t) => !t.forced && !t.comment)
  return other >= 0 ? other : null
}

// resolveAudio is the index of the audio track a playback starts on, or
// null when the file has none.
export function resolveAudio(levels: Level[], tracks: Track[]): number | null {
  for (const l of levels) {
    const i = chooseTrack('audio', tracks, { lang: l.audio_lang, title: l.audio_title, channels: l.audio_channels })
    if (i !== null) return i
  }
  return defaultAudio(tracks)
}

// otherAudio says that the audio that plays is not in the person's audio
// language, as level n sees it: that of the first level from n down that
// names an audio track, else of the first of all that does. With no
// language there, that it is not the file's default track.
function otherAudio(levels: Level[], n: number, audio: Track[], playing: number | null): boolean {
  if (playing === null) return false
  const want = lang((levels.slice(n).find(namesAudio) ?? levels.find(namesAudio))?.audio_lang)
  if (!want) return playing !== defaultAudio(audio)
  const is = lang(audio[playing].lang)
  return is !== '' && is !== want
}

// forcedTrack is the forced track of a language that a level names, or null.
function forcedTrack(l: Level, tracks: Track[], language: string | null | undefined): number | null {
  const forced = tracks.map((t, i) => ({ t, i })).filter(({ t }) => t.forced)
  const i = chooseTrack('subtitle', forced.map(({ t }) => t), { lang: language, title: l.sub_title, forced: true })
  return i === null ? null : forced[i].i
}

// resolveSubtitle is the index of the subtitle track a playback starts on,
// or null for none, with the audio track that plays.
export function resolveSubtitle(levels: Level[], tracks: Track[], audio: Track[], playing: number | null): number | null {
  // decides is the most specific level that names a track, which says what
  // happens when none of them has one in this file.
  let decides: number | null = null
  for (const [n, l] of levels.entries()) {
    if (l.sub_mode === 'forced') {
      if (!l.sub_lang) {
        const spoken = playing === null ? '' : lang(audio[playing].lang)
        const i = forcedTrack(l, tracks, spoken)
        if (i !== null || spoken) return i
        const def = tracks.findIndex((t) => t.forced && t.default && !t.comment)
        return def >= 0 ? def : null
      }
      if (tracks.some((t) => lang(t.lang) === lang(l.sub_lang) && !t.comment)) return forcedTrack(l, tracks, l.sub_lang)
    } else if (l.sub_mode === 'on' || l.sub_mode === 'auto') {
      if (!namesSubtitle(l)) continue
      if (l.sub_mode === 'auto' && !otherAudio(levels, n, audio, playing)) return null
      const i = chooseTrack('subtitle', tracks, { lang: l.sub_lang, title: l.sub_title, forced: l.sub_forced })
      if (i !== null) return i
    } else return null // off, or a way a newer server has (D61)
    decides ??= n
  }
  const last = levels[decides ?? levels.length - 1]
  if (!last || last.sub_mode === 'forced') return null
  // Every level was skipped: what the person chose to hear last counts.
  if (decides === null && last.sub_mode === 'auto' && !otherAudio(levels, 0, audio, playing)) return null
  return defaultSubtitle(tracks)
}
