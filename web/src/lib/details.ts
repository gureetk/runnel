// SPDX-License-Identifier: GPL-3.0-or-later
// The details this tab has fetched, so that a page opened before draws in
// full at once the next time, while the server is asked again (D36). Kept
// for the person who fetched them, at most 40, the oldest dropped first.
import type { Detail } from './api.ts'

const kept = new Map<string, Detail>()
const most = 40

export function keep(token: string, d: Detail) {
  const k = `${token}:${d.id}`
  kept.delete(k)
  kept.set(k, d)
  while (kept.size > most) kept.delete(kept.keys().next().value as string)
}

export function recall(token: string, id: number): Detail | undefined {
  return kept.get(`${token}:${id}`)
}
