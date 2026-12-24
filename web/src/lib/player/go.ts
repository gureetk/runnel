// SPDX-License-Identifier: GPL-3.0-or-later
// Going to the player. Every Play button goes through play, which notes when
// it was pressed, for the time to the first frame (docs/04-api.md, section
// 7.6, timings).
import { here } from '../location.svelte.ts'

export interface Ask {
  fromStart?: boolean
  file?: number
}

export function playAddress(item: number, ask: Ask = {}): string {
  const q = new URLSearchParams()
  if (ask.file) q.set('file', String(ask.file))
  if (ask.fromStart) q.set('from', 'start')
  const s = q.toString()
  return `/play/${item}${s ? '?' + s : ''}`
}

let pressedAt = 0

// note marks the press of a link that leads to the player.
export function note() {
  pressedAt = performance.now()
}

export function play(item: number, ask: Ask = {}, replace = false) {
  note()
  here.go(playAddress(item, ask), { replace })
}

// pressed is when the Play button that led here was pressed, on the page's
// clock, or now when a player was opened otherwise.
export function pressed(): number {
  const at = pressedAt
  pressedAt = 0
  return at && performance.now() - at < 10_000 ? at : performance.now()
}
