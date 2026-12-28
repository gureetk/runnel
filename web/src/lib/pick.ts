// SPDX-License-Identifier: GPL-3.0-or-later
// What the Home pick banner says and its tab-scoped skip state
// (docs/18-web-interface.md, section 5, Home). Pure helpers are tested without
// a browser.
import type { Card } from './api.ts'
import { duration } from './cards.ts'
import { count as wordCount } from './words.ts'

// pickEyebrow is the line above the banner's title: "Today's pick · Film ·
// Adventure, Drama" or "Another pick · Series · Drama", with at most two
// genres. When skip % count is 0 it is the day's first pick.
export function pickEyebrow(card: Pick<Card, 'type' | 'genres'>, skip: number, count: number): string {
  const lead = count > 0 && skip % count !== 0 ? 'Another pick' : "Today's pick"
  const kind = card.type === 'series' ? 'Series' : 'Film'
  const genres = card.genres?.slice(0, 2).join(', ')
  return [lead, kind, genres].filter(Boolean).join(' · ')
}

// pickMeta is the line under the banner's title: "2019 · 1 h 52 min · ★ 7.8"
// for a film, "2022 · 2 seasons · ★ 8.1" for a series, omitting anything
// missing.
export function pickMeta(card: Pick<Card, 'type' | 'year' | 'runtime_ms' | 'counts' | 'rating'>): string {
  const parts: string[] = []
  if (card.year) parts.push(String(card.year))
  if (card.type === 'series') {
    if (card.counts?.seasons) parts.push(wordCount(card.counts.seasons, 'season', 'seasons'))
  } else if (card.runtime_ms) {
    parts.push(duration(card.runtime_ms))
  }
  if (card.rating) parts.push(`★ ${card.rating.toFixed(1)}`)
  return parts.join(' · ')
}

// pickPlayLabel is the Play button's word: "Resume" when the play target is in
// progress, "Play" otherwise.
export function pickPlayLabel(playPositionMS: number): 'Resume' | 'Play' {
  return playPositionMS > 0 ? 'Resume' : 'Play'
}

// Tab-scoped skip state kept in memory so navigating to an item and back keeps
// the same pick, while a reload starts at 0 and switching person clears it.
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
