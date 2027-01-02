// SPDX-License-Identifier: GPL-3.0-or-later
// The random picks at the top of Home (docs/18-web-interface.md, section 5,
// Home; D127): which the page asks the server for, what it draws of the
// answers, and the tab's own place in the order. Tested without a browser.
import type { Card, HomePick } from './api.ts'

// atOnce is how many picks the row shows, and how far Shuffle moves on.
export const atOnce = 3

export interface Picks {
  day: string
  count: number
  // skip is the one these were asked from, which a new day puts back to 0.
  skip: number
  cards: Card[]
}

// askPicks asks for the picks from skip on, all at once, and draws them in
// that order, each item once: with fewer eligible than atOnce the server goes
// round. Answers of different days (asked across midnight), or of another day
// than the page had, are no set to go on from, so it asks again from the day's
// first. It gives all of them or, when any of the calls fails, null.
export async function askPicks(ask: (skip: number) => Promise<HomePick>, skip: number, day: string): Promise<Picks | null> {
  const from = (s: number) => Promise.all(Array.from({ length: atOnce }, (_, i) => ask(s + i)))
  const oneDay = (all: HomePick[]) => all.every((a) => a.day === all[0].day)
  try {
    let all = await from(skip)
    if (!oneDay(all) || (skip !== 0 && day !== '' && all[0].day !== day)) {
      skip = 0
      all = await from(0)
      if (!oneDay(all)) return null
    }
    const cards = new Map<number, Card>()
    for (const a of all) if (a.pick && !cards.has(a.pick.item.id)) cards.set(a.pick.item.id, a.pick.item)
    return { day: all[0].day, count: all[0].count, skip, cards: [...cards.values()] }
  } catch {
    return null
  }
}

// pickLine is the line above a pick's title: "Film · Adventure, Drama" or
// "Series · Drama", with at most two genres.
export function pickLine(card: Pick<Card, 'type' | 'genres'>): string {
  const genres = card.genres?.slice(0, 2).join(', ')
  return [card.type === 'series' ? 'Series' : 'Film', genres].filter(Boolean).join(' · ')
}

// Tab-scoped skip state kept in memory so navigating to an item and back keeps
// the same picks, while a reload starts at 0 and switching person clears it.
let remembered: { userId: number; day: string; skip: number } | null = null

export function rememberedPick(userId: number): { day: string; skip: number } {
  if (remembered && remembered.userId === userId) {
    return { day: remembered.day, skip: remembered.skip }
  }
  remembered = null
  return { day: '', skip: 0 }
}

export function rememberPick(userId: number, day: string, skip: number) {
  remembered = { userId, day, skip }
}

export function clearRememberedPick() {
  remembered = null
}
