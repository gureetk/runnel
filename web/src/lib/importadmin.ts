// SPDX-License-Identifier: GPL-3.0-or-later
// The words of Import from Jellyfin (docs/18-web-interface.md, section 5):
// who maps to whom at first, the paths as the server takes them, and the
// report as an admin reads it. Pure, so that it is tested without a
// browser.
import type { ImportReport } from './api.ts'
import { n } from './admin.ts'

// firstMapping maps each Jellyfin user to the person here of the same
// name, compared without case as the server compares them, or to nobody.
export function firstMapping(jellyfin: string[], here: string[]): Record<string, string> {
  const out: Record<string, string> = {}
  for (const j of jellyfin) out[j] = here.find((h) => h.toLowerCase() === j.toLowerCase()) ?? ''
  return out
}

// users is the request's map, without those not imported.
export function users(mapping: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(mapping).filter(([, v]) => v))
}

// paths keeps the pairs that have both sides, trimmed.
export function paths(rows: { from: string; to: string }[]): { from: string; to: string }[] {
  return rows.map((r) => ({ from: r.from.trim(), to: r.to.trim() })).filter((r) => r.from && r.to)
}

// pathProblem says what is wrong with a pair, as the server would refuse
// it: both sides absolute.
export function pathProblem(r: { from: string; to: string }): string {
  const from = r.from.trim()
  const to = r.to.trim()
  if (!from && !to) return ''
  if (!from || !to) return 'Fill in both, or neither.'
  if (!from.startsWith('/') || !to.startsWith('/')) return 'Both are absolute paths, starting with /.'
  return ''
}

// share is "96%" of what joined.
export function share(r: Pick<ImportReport, 'joined' | 'not_joined'>): string {
  const all = r.joined + r.not_joined
  if (!all) return ''
  return `${Math.floor((r.joined * 100) / all)}% of ${n(all)}`
}

// statesLine is "ada 5,120 · noor 2,210", or that nobody is mapped.
export function statesLine(states: Record<string, number>): string {
  const e = Object.entries(states)
  if (!e.length) return 'Nobody mapped'
  return e.map(([who, c]) => `${who} ${n(c)}`).join(' · ')
}

// leftOut says how many favourites did not go onto a My list, since only
// films, series and home videos do, or nothing when none was left out.
// Null is a count that Jellyfin failed to give; a report from before there
// was one has none, and says nothing.
export function leftOut(count: number | null | undefined): string {
  if (count === null) return 'Jellyfin could not count the favourites that were left out: My list holds films, series and home videos, and not episodes, seasons, collections or people.'
  if (!count) return ''
  return `${n(count)} ${count === 1 ? 'favourite was' : 'favourites were'} left out: My list holds films, series and home videos, and not episodes, seasons, collections or people.`
}

export const typeName = (t: string): string => ({ movie: 'Film', series: 'Series', episode: 'Episode', video: 'Video' })[t] ?? t
