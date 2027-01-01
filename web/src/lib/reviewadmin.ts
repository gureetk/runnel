// SPDX-License-Identifier: GPL-3.0-or-later
// The words of Review and match (docs/18-web-interface.md, section 5): why
// an item waits, its pill, a candidate's score and kind, and a line of a
// series match's preview. Pure, so that it is tested without a browser.
import { ApiError, type Image, type MatchChoice, type MatchNow, type MatchPreview, type ReviewItem, type UnlistedEpisode } from './api.ts'
import { n } from './admin.ts'

export const score = (x: number): string => x.toFixed(2)

// What the list says of a title whose folder, in a folder of titles, has
// no year in its name and holds no season folder.
const stray = 'Its folder has no year and no season folder, so it was read as a title of its own'

// why is the line under an item in the list (docs/04-api.md, section 8.4):
// the matcher's reason, then that it is the same series as another, and
// that its folder fits no rule when it does not.
export function why(w: ReviewItem['why']): string {
  const lines = w.reason === 'stray' || w.reason === 'same_series' ? [] : [reason(w)]
  if (w.same_as) lines.push(`Matched as the same series as ${w.same_as.title}`)
  if (w.stray) lines.push(stray)
  return lines.join('. ') || reason(w)
}

function reason(w: ReviewItem['why']): string {
  const c = w.candidates ?? 0
  const some = `${n(c)} ${c === 1 ? 'candidate' : 'candidates'}`
  switch (w.reason) {
    case 'no_results':
      return 'No results'
    case 'low_score':
      return `${some}, best ${score(w.best ?? 0)}`
    case 'too_close':
      return `${some} too close to tell apart, ${score(w.best ?? 0)} and ${score(w.second ?? 0)}`
    case 'id_not_found':
      return 'The id in its name is not at TMDB'
    case 'unmapped':
      return `${n(w.files ?? 0)} ${w.files === 1 ? 'file does' : 'files do'} not map to TMDB's episodes`
    case 'unlisted':
      return `${episodes(w.episodes ?? 0)} that TMDB does not list`
    case 'not_searched':
      return 'Not searched for yet'
    case 'unnumbered':
      return 'An episode without a number'
    default:
      return w.reason
  }
}

export function pill(state: ReviewItem['state']): { label: string; tone: 'error' | 'warn' } {
  return state === 'unmatched' ? { label: 'Unmatched', tone: 'error' } : { label: 'Not sure', tone: 'warn' }
}

export const kindName = (type: ReviewItem['type']): string => (type === 'movie' ? 'Film' : type === 'series' ? 'Series' : 'Episode')

export const episodes = (x: number): string => `${n(x)} ${x === 1 ? 'episode' : 'episodes'}`

// notListed is whether a series waits, though it is matched, for episodes
// that TMDB does not list.
export const notListed = (w: ReviewItem['why']): boolean => w.reason === 'unlisted' || w.reason === 'unmapped'

// unlistedLine is an episode that TMDB does not list, in the list of them:
// its season and number, "S1 E13" or "S1 E13–14", and its file's name.
export function unlistedLine(e: Pick<UnlistedEpisode, 'season' | 'episode' | 'episode_end' | 'path'>): { number: string; file: string } {
  return {
    number: `S${e.season} E${e.episode}${e.episode_end && e.episode_end > e.episode ? `–${e.episode_end}` : ''}`,
    file: e.path.split('/').pop() ?? '',
  }
}

// sample is a line of the preview: "File 1 → S1 E1 · The Long Swim",
// "File 113 → does not map".
export function sample(s: MatchPreview['samples'][number]): string {
  if (s.season === null || s.episode === null) return `File ${s.n} → does not map`
  return `File ${s.n} → S${s.season} E${s.episode}${s.title ? ` · ${s.title}` : ''}`
}

// mapped is the preview's summary: "112 files, all of them map", "112
// files: 100 map, 12 do not".
export function mapped(p: Pick<MatchPreview, 'files' | 'mapped' | 'unmapped'>): string {
  const files = `${n(p.files)} ${p.files === 1 ? 'file' : 'files'}`
  if (!p.files) return 'No numbered files'
  if (!p.unmapped) return `${files}, ${p.files === 1 ? 'and it maps' : 'all of them map'}`
  return `${files}: ${n(p.mapped)} map, ${n(p.unmapped)} do not`
}

// The furthest the server takes each offset, either way (docs/04-api.md,
// section 8.4).
export const offsetLimits = { season: 100, episode: 10_000 }

// offset reads an offset field: a whole number, possibly negative, no
// further from 0 than most, or nothing for 0. NaN when it is not one.
export function offset(v: string, most: number): number {
  const t = v.trim()
  if (!t) return 0
  return /^-?\d+$/.test(t) && Math.abs(Number(t)) <= most ? Number(t) : NaN
}

// showNumbering is whether the series match dialog shows its numbering
// options: once shown (by the button or by a preview with unmapped files),
// they stay shown until the dialog closes so nothing jumps while someone
// uses them.
export function showNumbering(wasShown: boolean, preview: Pick<MatchPreview, 'unmapped'> | null): boolean {
  return wasShown || (preview?.unmapped ?? 0) > 0
}

// Choice is the title at TMDB that an item is to be matched to. Its poster
// is TMDB's address of one, or for the match an item has, the item's own.
export interface Choice {
  id: string
  title: string
  year: number | null
  poster: string | Image | null
}

// choiceOf is the match an item has, as the dialog shows a choice, or null
// without one.
export function choiceOf(m: Pick<MatchNow, 'provider' | 'value' | 'title' | 'year' | 'poster'>): Choice | null {
  return m.provider === 'tmdb' && m.value ? { id: m.value, title: m.title, year: m.year, poster: m.poster } : null
}

// handMade is the match by hand that an item has, to be saved again when a
// change of it is undone, or null for an item without one.
export function handMade(m: Pick<MatchNow, 'match' | 'provider' | 'value' | 'numbering' | 'season_offset' | 'episode_offset'> | null): MatchChoice | null {
  if (m?.match.state !== 'manual' || m.provider !== 'tmdb' || !m.value) return null
  return { provider: 'tmdb', value: m.value, numbering: m.numbering ?? '', season_offset: m.season_offset, episode_offset: m.episode_offset }
}

// numbered says how the match an item has numbers its files: "Numbered as
// the names say", "Numbered by season, episode offset 12".
export function numbered(m: Pick<MatchNow, 'numbering' | 'season_offset' | 'episode_offset' | 'anime_lists'>): string {
  const by = m.anime_lists ?? m
  const how = m.anime_lists
    ? 'by Anime-Lists'
    : m.numbering === 'seasons'
      ? 'by season'
      : m.numbering === 'absolute'
        ? 'in one running count'
        : 'as the names say'
  return [
    `Numbered ${how}`,
    by.season_offset ? `season offset ${by.season_offset}` : '',
    by.episode_offset ? `episode offset ${by.episode_offset}` : '',
  ]
    .filter(Boolean)
    .join(', ')
}

// matchProblem is what a failed call of matching says.
export function matchProblem(e: unknown): string {
  if (!(e instanceof ApiError)) return String(e)
  if (e.code === 'no_key') return 'There is no metadata key: matching needs one. Set it in About.'
  if (e.code === 'upstream') return 'TMDB cannot be asked right now. Try again.'
  if (e.status === 404) return 'This item is not there any more.'
  if (e.status === 0) return "Can't reach the server. Try again."
  return e.message
}
