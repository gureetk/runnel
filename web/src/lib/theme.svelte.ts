// SPDX-License-Identifier: GPL-3.0-or-later
// Which colourway the page is in: Paper when the system is dark, Lagoon when
// it is light, unless this browser chose one in Settings, which sets
// data-theme on the root (docs/18-web-interface.md, section 3).

import { lasting } from './storage.ts'

export type ThemeChoice = 'system' | 'lagoon' | 'paper'
const key = 'runnel.theme'

const dark = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null

let system = $state<'paper' | 'lagoon'>(dark?.matches ? 'paper' : 'lagoon')
dark?.addEventListener('change', (e) => {
  system = e.matches ? 'paper' : 'lagoon'
})

function read(v: string | null): ThemeChoice {
  return v === 'lagoon' || v === 'paper' ? v : 'system'
}

function apply(c: ThemeChoice) {
  if (c === 'system') delete document.documentElement.dataset.theme
  else document.documentElement.dataset.theme = c
}

// The first choice is applied from its own value, before the first page is
// drawn; the state follows it from there.
const first = read(lasting.getItem(key))
let choice = $state<ThemeChoice>(first)
apply(first)
// Another tab chose.
addEventListener('storage', (e) => {
  if (e.key !== key) return
  choice = read(e.newValue)
  apply(choice)
})

export const theme = {
  get current(): 'paper' | 'lagoon' {
    return choice === 'system' ? system : choice
  },
  get choice(): ThemeChoice {
    return choice
  },
  set choice(c: ThemeChoice) {
    choice = c
    if (c === 'system') lasting.removeItem(key)
    else lasting.setItem(key, c)
    apply(c)
  },
}
