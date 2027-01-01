// SPDX-License-Identifier: GPL-3.0-or-later
// What a playback starts with: the version and part, the place, and the
// audio and subtitle tracks (docs/10-clients.md, section 3). Pure, so that
// it is tested without a browser.
import type { Detail, MediaFile, Prefs } from '../api.ts'
import { versions, type Version } from '../facts.ts'
import { choiceOf } from '../settings.ts'
import { lang, resolveAudio, resolveSubtitle } from './choose.ts'

export type AudioTrack = MediaFile['audio'][number]
export type SubTrack = MediaFile['subtitles'][number]

// How a page draws a subtitle track: its own text for a plain one, libass
// for a styled one, and not at all for pictures.
export function subKind(t: Pick<SubTrack, 'codec'>): 'plain' | 'styled' | 'picture' {
  switch (t.codec) {
    case 'subrip':
    case 'webvtt':
    case 'mov_text':
    case 'text':
      return 'plain'
    case 'ass':
    case 'ssa':
      return 'styled'
    default:
      return 'picture'
  }
}

// drawable are the subtitle tracks a page can show.
export function drawable(file: MediaFile): SubTrack[] {
  return file.subtitles.filter((t) => subKind(t) !== 'picture' && (t.idx !== null || !!t.external_id))
}

// picturesOnly is a file whose only subtitles are pictures, which the page
// cannot show (D40).
export function picturesOnly(file: MediaFile | undefined): boolean {
  return !!file && file.subtitles.length > 0 && drawable(file).length === 0
}

// audible are the audio tracks a page can be sent: the file's own, which
// the server can copy or decode. A sound file beside the video is not one.
export function audible(file: MediaFile): AudioTrack[] {
  return file.audio.filter((a) => a.idx !== null && (a.in_transcode !== false || !!a.mp4_codecs))
}

export interface Start {
  version: Version
  part: number
  // atMs is where to start within that part.
  atMs: number
}

// partStart is how much of the item the parts before part i hold.
export function partStart(v: Version, i: number): number {
  return v.files.slice(0, i).reduce((n, f) => n + (f.duration_ms ?? 0), 0)
}

// locate is the part that holds a place in the item, and the place within
// it. A place at or past the end is the item's start.
export function locate(v: Version, itemMs: number): { part: number; atMs: number } {
  let at = Math.max(0, itemMs)
  for (let i = 0; i < v.files.length; i++) {
    const d = v.files[i].duration_ms
    // A part of unknown length holds the rest.
    if (d === null || at < d) return { part: i, atMs: at }
    at -= d
  }
  return { part: 0, atMs: 0 }
}

// startAt chooses the file to play and where: the version asked for, or the
// one the position was saved from, or the card's own; and the saved place,
// unless from the beginning. It is null when the item has no file to play.
export function startAt(d: Detail, opts: { fileId?: number; fromStart?: boolean } = {}): Start | null {
  const all = versions(d.files ?? [])
  const holding = (id: number | null | undefined) => (id == null ? undefined : all.find((v) => v.files.some((f) => f.id === id)))
  const here = (v: Version | undefined) => (v && v.files.every((f) => f.available) ? v : undefined)
  const saved = !opts.fromStart && d.state && d.state.position_ms > 0 ? d.state : null
  const version =
    holding(opts.fileId) ??
    here(holding(saved?.file_id)) ??
    here(holding(d.play?.file_id)) ??
    all.find((v) => v.files.every((f) => f.available)) ??
    all[0]
  if (!version) return null
  return { version, ...locate(version, saved?.position_ms ?? 0) }
}

// levelsOf are a person's choices for an item, the most specific first
// (docs/04-api.md, section 2.2; D110). A server without prefs_levels sends
// one, and an item with none has none.
export function levelsOf(d: Detail | null): Prefs[] {
  return d?.prefs ? [d.prefs, ...(d.prefs_fallback ?? [])] : []
}

// pickAudio is the audio track a playback starts on.
export function pickAudio(file: MediaFile, levels: Prefs[]): AudioTrack | null {
  const tracks = audible(file)
  const i = resolveAudio(levels, tracks)
  return i === null ? null : tracks[i]
}

// pickSubtitle is the subtitle track a playback starts on, or null for
// none, with the audio track that plays.
export function pickSubtitle(file: MediaFile, levels: Prefs[], audio: AudioTrack | null): SubTrack | null {
  const tracks = drawable(file)
  const heard = audible(file)
  const playing = heard.findIndex((a) => a.idx === audio?.idx)
  const i = resolveSubtitle(levels, tracks, heard, playing < 0 ? null : playing)
  return i === null ? null : tracks[i]
}

// A title longer than the server takes is not sent (section 7.8).
function kept(title: string | null | undefined): string | null {
  return title && new TextEncoder().encode(title).length <= 200 ? title : null
}

// withAudio is the choice to store after a person picked an audio track, or
// null when nothing is to be stored: a commentary's pick names nothing the
// next episode could take.
export function withAudio(now: Prefs, a: AudioTrack): Prefs | null {
  if (a.comment) return null
  return { ...choiceOf(now), audio_lang: a.lang ?? null, audio_title: kept(a.title), audio_channels: a.channels ?? null }
}

// withSubtitle is the choice to store after a person picked a subtitle
// track of a file, Off or Forced only. Forced only keeps a language that the
// file has: with another one the next level would be asked, which may show
// full subtitles, and with none it is the audio's.
export function withSubtitle(now: Prefs, pick: SubTrack | 'off' | 'forced', file: MediaFile): Prefs | null {
  if (pick === 'off') return { ...choiceOf(now), sub_mode: pick }
  if (pick === 'forced') {
    const has = !!now.sub_lang && drawable(file).some((t) => lang(t.lang) === lang(now.sub_lang) && !t.comment)
    return { ...choiceOf(now), sub_mode: pick, ...(has ? {} : { sub_lang: null, sub_title: null, sub_forced: null }) }
  }
  if (pick.comment) return null
  return { ...choiceOf(now), sub_mode: 'on', sub_lang: pick.lang ?? null, sub_title: kept(pick.title), sub_forced: pick.forced }
}

export const noPrefs: Prefs = { audio_lang: null, sub_lang: null, sub_mode: 'off' }
