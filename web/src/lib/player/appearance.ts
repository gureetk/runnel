// SPDX-License-Identifier: GPL-3.0-or-later
// How subtitles look and what a player does by itself, as each person has
// chosen in this browser (DS7; docs/18-web-interface.md, section 5,
// Settings). Kept in the browser, under the person's own keys.
import { personPrefix } from '../people.ts'
import { lasting } from '../storage.ts'

export const sizes = { smaller: 0.85, default: 1, larger: 1.2, largest: 1.45 } as const
export const lifts = { bottom: 0, higher: 0.05, highest: 0.1 } as const

export interface Settings {
  size: keyof typeof sizes
  position: keyof typeof lifts
  // box puts plain subtitles on a dark box. Styled ones keep their look.
  box: boolean
  // next starts the next episode by itself.
  next: boolean
}

export const defaults: Settings = { size: 'default', position: 'bottom', box: false, next: true }

const key = (user: number) => `${personPrefix(user)}player`

// parse takes what was stored, field by field: one that is missing or not
// known is the default.
export function parse(text: string | null): Settings {
  let v: Partial<Settings> = {}
  try {
    v = (JSON.parse(text ?? '{}') ?? {}) as Partial<Settings>
  } catch {
    // nothing kept
  }
  return {
    size: v.size !== undefined && Object.hasOwn(sizes, v.size) ? v.size : defaults.size,
    position: v.position !== undefined && Object.hasOwn(lifts, v.position) ? v.position : defaults.position,
    box: typeof v.box === 'boolean' ? v.box : defaults.box,
    next: typeof v.next === 'boolean' ? v.next : defaults.next,
  }
}

export function load(user: number, store: Storage = lasting): Settings {
  return parse(store.getItem(key(user)))
}

export function save(user: number, s: Settings, store: Storage = lasting) {
  store.setItem(key(user), JSON.stringify(s))
}
