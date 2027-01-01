// SPDX-License-Identifier: GPL-3.0-or-later
// What an item's page says: its main action, its meta line, its facts, its
// episodes and its credits (docs/18-web-interface.md, section 5). Pure, so
// that it is tested without a browser.
import type { Card, CreditEntry, Detail } from './api.ts'
import { duration, episodeCode, left, recorded } from './cards.ts'
import { count } from './words.ts'

// The line under a film's actions when the browser can show none of its
// subtitles (D40).
export const pictureSubtitles = "Its subtitles are pictures, which can't be shown in a browser."

// mainAction is what the main button says it would do: "Play", "Resume ·
// 1 h 11 min left", for a series "Resume S1 E5 · 16 min left", "Play S1 E6"
// or "Play from start", for a collection "Resume Paper Comets".
export function mainAction(d: Detail, resumeCard?: Pick<Card, 'runtime_ms' | 'state'> | null): string {
  if (!d.available) return 'Not available'
  switch (d.type) {
    case 'series': {
      const r = d.resume
      if (!r || (d.counts?.episodes && d.counts.unplayed === 0)) return 'Play from start'
      const code = episodeCode({ season: r.season, episode: r.episode ?? null }) || 'the next episode'
      if (r.position_ms > 0) {
        const l = resumeCard ? left(resumeCard) : null
        return [`Resume ${code}`, l].filter(Boolean).join(' · ')
      }
      return `Play ${code}`
    }
    case 'collection': {
      const r = d.resume
      const film = d.items?.find((i) => i.id === r?.id)
      if (!r || !film) return 'Play from start'
      return `${r.position_ms > 0 ? 'Resume' : 'Play'} ${film.title}`
    }
    default: {
      const l = left(d)
      return l ? `Resume · ${l}` : 'Play'
    }
  }
}

// rating says the provider's rating with one decimal.
// noDetails is a film or a series with nothing of a provider's to draw: no
// artwork, and no match made. A home video has none to have.
export function noDetails(d: Pick<Detail, 'type' | 'images' | 'match'>): boolean {
  return d.type !== 'video' && !d.images?.poster && !d.images?.backdrop && d.match?.state !== 'matched' && d.match?.state !== 'manual'
}

// canMatch is whether an admin is offered "Match it": the item waits for a
// match, or was left without one.
export function canMatch(d: Pick<Detail, 'match'>): boolean {
  return !!d.match && ['unmatched', 'review', 'ignored'].includes(d.match.state)
}

// canChange is whether an admin is offered "Change match": the item has a
// match, or it has artwork and its detail, which says, has not come yet.
export function canChange(d: Pick<Detail, 'type' | 'images' | 'match'>): boolean {
  return d.match ? d.match.state === 'matched' || d.match.state === 'manual' : !noDetails(d)
}

export function rating(r: number | undefined): string | null {
  return r ? r.toFixed(1) : null
}

// meta is the line under an item's title, without its rating, which the
// page draws with its star: a film's year, runtime and certificate; a
// series' year, seasons and certificate; a home video's date and runtime.
export function meta(d: Detail): string[] {
  switch (d.type) {
    case 'series':
      return [d.year ? String(d.year) : null, d.counts?.seasons ? count(d.counts.seasons, 'season', 'seasons') : null, d.content_rating ?? null].filter(
        (x): x is string => !!x,
      )
    case 'video':
      return [recorded(d.date), d.runtime_ms ? duration(d.runtime_ms) : null].filter((x): x is string => !!x)
    default:
      return [d.year ? String(d.year) : null, d.runtime_ms ? duration(d.runtime_ms) : null, d.content_rating ?? null].filter((x): x is string => !!x)
  }
}

// day is a date as the pages write it: "3 March 2026", from a time in
// milliseconds.
export function day(ms: number | undefined): string | null {
  if (!ms) return null
  return new Date(ms).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' })
}

// shortDay is an episode's date: "12 Apr 2021".
export function shortDay(date: string | undefined): string | null {
  if (!date) return null
  const [y, m, d] = date.split('-').map(Number)
  if (!y || !m || !d) return null
  return new Date(Date.UTC(y, m - 1, d)).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' })
}

// names joins the names of the crew in a role, the first three and how
// many more: Cast and crew below has them all.
function names(crew: CreditEntry[], test: (c: CreditEntry) => boolean): string | null {
  const n = crew.filter(test).map((c) => c.name)
  if (!n.length) return null
  return n.length > 3 ? `${n.slice(0, 3).join(', ')} and ${n.length - 3} more` : n.join(', ')
}

export type Fact = [label: string, value: string]

// facts are the short list beside a film's or a series' main column:
// Genres and Added at once, and with the credits Director, Writer or
// Created by, and Original title where it differs.
export function facts(d: Detail): Fact[] {
  const out: Fact[] = []
  if (d.genres?.length) out.push(['Genres', d.genres.join(', ')])
  const crew = d.credits?.crew ?? []
  if (d.type === 'series') {
    const by = names(crew, (c) => c.role.split(', ').includes('Creator'))
    if (by) out.push(['Created by', by])
    if (d.counts?.seasons) out.push(['Seasons', [d.counts.seasons, d.counts.episodes ? count(d.counts.episodes, 'episode', 'episodes') : null].filter(Boolean).join(' · ')])
    if (d.counts?.episodes) out.push(['Unwatched', String(d.counts.unplayed ?? 0)])
  } else {
    for (const [dept, one, many] of [
      ['Directing', 'Director', 'Directors'],
      ['Writing', 'Writer', 'Writers'],
    ]) {
      const n = crew.filter((c) => c.department === dept).length
      const who = names(crew, (c) => c.department === dept)
      if (who) out.push([n > 1 ? many : one, who])
    }
  }
  if (d.original_title && d.original_title !== d.title) out.push(['Original title', d.original_title])
  const added = day(d.added_at)
  if (added && d.type !== 'series') out.push(['Added', added])
  return out
}

// people is the Cast and crew row: the cast in billing order, then
// directing, then writing, each person once with every role of theirs.
export function people(d: Detail): CreditEntry[] {
  const c = d.credits
  if (!c) return []
  const crew = [...c.crew].sort((a, b) => rank(a) - rank(b))
  return [...c.cast, ...crew]
}

function rank(c: CreditEntry): number {
  return c.department === 'Directing' ? 0 : c.department === 'Writing' ? 1 : 2
}

// role is a credit's second line: the character, with a series' episode
// count ("Edda · 12 episodes"), or the job.
export function role(c: CreditEntry): string {
  return [c.role, c.episodes ? count(c.episodes, 'episode', 'episodes') : null].filter(Boolean).join(' · ')
}

// episodeTitle is an episode's first line: "5. The Quiet Morning",
// "5–6. Two in one", or its title alone without a number (A5).
export function episodeTitle(e: Pick<Card, 'title' | 'episode' | 'episode_end'>): string {
  if (e.episode === null || e.episode === undefined) return e.title
  return `${e.episode}${e.episode_end ? `–${e.episode_end}` : ''}. ${e.title}`
}

// episodeLine is an episode's meta line: "24 min · 12 Apr 2021 · 16 min left".
export function episodeLine(e: Card): string {
  return [e.runtime_ms ? duration(e.runtime_ms) : null, shortDay(e.date), left(e)].filter(Boolean).join(' · ')
}

// seasonChip names a season among the chips: "Season 1", "Specials", and
// what is left unwatched in the seasons not chosen.
export function seasonChip(s: { season: number; title: string; counts: { episodes: number; unplayed: number } }, chosen: boolean): string {
  const name = s.title || (s.season === 0 ? 'Specials' : `Season ${s.season}`)
  if (chosen || !s.counts.unplayed || s.counts.unplayed === s.counts.episodes) return name
  return `${name} · ${s.counts.unplayed} unwatched`
}

// collectionLine is a collection's meta line: "2 films · 2019–2023 · 1 in
// progress".
export function collectionLine(d: Pick<Detail, 'items'>): string[] {
  const films = d.items ?? []
  const years = films.map((f) => f.year).filter((y): y is number => !!y)
  const lo = Math.min(...years)
  const hi = Math.max(...years)
  const started = films.filter((f) => f.state && !f.state.played && f.state.position_ms > 0).length
  return [
    count(films.length, 'film', 'films'),
    years.length ? (lo === hi ? String(lo) : `${lo}–${hi}`) : null,
    started ? `${started} in progress` : null,
  ].filter((x): x is string => !!x)
}

// earlier are the episodes before one in a season's list: what "Mark
// earlier episodes as played" marks.
export function earlier(episodes: Card[], id: number): number[] {
  const i = episodes.findIndex((e) => e.id === id)
  return i > 0 ? episodes.slice(0, i).filter((e) => !e.state?.played).map((e) => e.id) : []
}

export interface Ask {
  title: string
  body: string
  yes: string
}

// ask is the question before marking a whole season, series or collection
// (docs/18-web-interface.md, section 5, A series).
export function ask(what: { type: 'series' | 'season' | 'collection'; title: string; n: number; season?: number }, on: boolean): Ask {
  const done = on ? 'played' : 'unplayed'
  const all = what.n === 2 ? 'Both' : `All ${what.n}`
  const yes = `Mark as ${done}`
  switch (what.type) {
    case 'season': {
      const name = what.season === 0 ? 'the specials' : `season ${what.season}`
      return {
        title: `Mark ${name} as ${done}?`,
        body: `${what.n === 1 ? 'Its one episode' : `${all} episodes of ${name}`} of ${what.title} will be marked as ${done}, and their progress cleared.`,
        yes,
      }
    }
    case 'collection':
      return { title: `Mark the collection as ${done}?`, body: `${all} films of ${what.title} will be marked as ${done}, and their progress cleared.`, yes }
    default:
      return {
        title: `Mark the whole series as ${done}?`,
        body: `${what.n === 1 ? 'Its one episode' : `${all} episodes`} of ${what.title} will be marked as ${done}, and their progress cleared.`,
        yes,
      }
  }
}
