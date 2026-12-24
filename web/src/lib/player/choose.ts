// SPDX-License-Identifier: GPL-3.0-or-later
// Which track a playback starts on (docs/10-clients.md, section 3, rule 5):
// the rule every client shares, so that the next episode comes on the same
// tracks. Its cases are in internal/api/testdata/track_choice.json. Pure.

export interface Track {
  lang?: string | null
  title?: string | null
  channels?: number | null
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
// null when it names none: the file's default is then taken.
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
