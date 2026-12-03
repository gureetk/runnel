// SPDX-License-Identifier: GPL-3.0-or-later
// What a card says and where it leads (docs/18-web-interface.md, section 5,
// Home). Pure, so that it is tested without a browser.
import type { Card } from './api.ts'
import { count } from './words.ts'

// href is the page a card opens: an item's own, or for an episode or a
// season its series' page with its season chosen (D30).
export function href(c: Pick<Card, 'id' | 'type' | 'series_id' | 'season'>): string {
  if ((c.type === 'episode' || c.type === 'season') && c.series_id) {
    return c.season === undefined || c.season === null ? `/item/${c.series_id}` : `/item/${c.series_id}?season=${c.season}`
  }
  return `/item/${c.id}`
}

// duration says a length as the design writes it: "52 min", "1 h 11 min".
export function duration(ms: number): string {
  const m = Math.max(1, Math.round(ms / 60_000))
  if (m < 60) return `${m} min`
  const h = Math.floor(m / 60)
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`
}

// left is how much of a started item is left to play, or null.
export function left(c: Pick<Card, 'runtime_ms' | 'state'>): string | null {
  const s = c.state
  if (!s || s.played || !s.position_ms || !c.runtime_ms || s.position_ms >= c.runtime_ms) return null
  return `${duration(c.runtime_ms - s.position_ms)} left`
}

// progress is how far a started item has been played, from 0 to 1, or null.
export function progress(c: Pick<Card, 'runtime_ms' | 'state'>): number | null {
  const s = c.state
  if (!s || s.played || !s.position_ms || !c.runtime_ms) return null
  return Math.min(1, Math.max(0.02, s.position_ms / c.runtime_ms))
}

// played says whether a card shows the played mark: a film or a video
// played, a series or a season with nothing left unplayed.
export function played(c: Pick<Card, 'type' | 'state' | 'counts'>): boolean {
  if (c.state) return c.state.played
  if ((c.type === 'series' || c.type === 'season') && c.counts?.episodes) return c.counts.unplayed === 0
  return false
}

// episodeCode is "S1 E5", "S1 E5–6", "E112" for a running count, or "S1"
// for an episode without a number (D51).
export function episodeCode(c: Pick<Card, 'season' | 'episode' | 'episode_end' | 'absolute'>): string {
  const s = c.season !== undefined && c.season !== null ? `S${c.season}` : ''
  if (c.episode === null || c.episode === undefined) return s
  const e = `E${c.episode}${c.episode_end ? `–${c.episode_end}` : ''}`
  return s ? `${s} ${e}` : e
}

// recorded is a home video's date as a person reads it: "12 March 2019".
export function recorded(date: string | undefined): string | null {
  if (!date) return null
  const [y, m, d] = date.split('-').map(Number)
  if (!y || !m || !d) return null
  return new Date(Date.UTC(y, m - 1, d)).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' })
}

const kinds: Record<string, string> = { movie: 'Film', series: 'Series', video: 'Video', collection: 'Collection', season: 'Season', episode: 'Episode' }

// seasons says how many seasons a series has, "2 seasons".
function seasons(c: Pick<Card, 'counts'>): string | null {
  const n = c.counts?.seasons
  return n ? count(n, 'season', 'seasons') : null
}

// cardTitle is the title a card shows: an episode's series, with its own
// title on the second line.
export function cardTitle(c: Pick<Card, 'type' | 'title' | 'series_title'>): string {
  return c.type === 'episode' && c.series_title ? c.series_title : c.title
}

export type Context = 'continue' | 'next' | 'recent' | 'grid' | 'search' | 'mixed' | 'folder'

// sub is a card's second line, which depends on the row or grid it is in.
export function sub(c: Card, ctx: Context): string {
  switch (ctx) {
    case 'continue': {
      const l = left(c)
      const where = c.type === 'episode' ? episodeCode(c) || kinds.episode : kinds[c.type] ?? ''
      return [where, l].filter(Boolean).join(' · ')
    }
    case 'next':
      if (c.type === 'episode') return [episodeCode(c), c.title].filter(Boolean).join(' · ')
      return kinds[c.type] ?? ''
    case 'folder':
      // A home video in its folder: its date and its length (A3).
      return [recorded(c.date), c.runtime_ms ? duration(c.runtime_ms) : null].filter(Boolean).join(' · ')
    case 'recent':
      if (c.type === 'series' && c.new_episodes) return count(c.new_episodes, 'new episode', 'new episodes')
      break
    case 'search':
    case 'mixed': {
      const what = kinds[c.type] ?? ''
      const detail = c.type === 'series' ? seasons(c) : c.type === 'video' ? recorded(c.date) : c.type === 'episode' ? [c.series_title, episodeCode(c)].filter(Boolean).join(' ') : c.year ? String(c.year) : null
      return [what, detail].filter(Boolean).join(' · ')
    }
  }
  if (c.type === 'video') return recorded(c.date) ?? ''
  if (c.type === 'series') return seasons(c) ?? (c.year ? String(c.year) : '')
  if (c.type === 'collection') return c.counts?.films ? count(c.counts.films, 'film', 'films') : ''
  return c.year ? String(c.year) : ''
}

// over is the line above a hero card's title: what is new, and its genres;
// a home video has its date there (A13).
export function over(c: Card): string {
  const genres = c.genres?.slice(0, 2).join(', ')
  switch (c.type) {
    case 'video':
      return ['New video', recorded(c.date)].filter(Boolean).join(' · ')
    case 'series':
      return [c.new_episodes ? count(c.new_episodes, 'new episode', 'new episodes') : 'New series', genres].filter(Boolean).join(' · ')
    case 'movie':
      return ['New film', genres].filter(Boolean).join(' · ')
  }
  return kinds[c.type] ?? ''
}

// label is what a screen reader says for a card: its title and second
// line, as one name.
export function label(title: string, line: string, extra: (string | false | null | undefined)[] = []): string {
  return [title, line, ...extra].filter(Boolean).join(', ')
}
