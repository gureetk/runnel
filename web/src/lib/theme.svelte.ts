// SPDX-License-Identifier: GPL-3.0-or-later
// Which colourway the page is in: Paper when the system is dark, Lagoon when
// it is light, unless the root carries a chosen data-theme.

const dark = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null

let system = $state<'paper' | 'lagoon'>(dark?.matches ? 'paper' : 'lagoon')
dark?.addEventListener('change', (e) => {
  system = e.matches ? 'paper' : 'lagoon'
})

export const theme = {
  get current(): 'paper' | 'lagoon' {
    const chosen = document.documentElement.dataset.theme
    return chosen === 'paper' || chosen === 'lagoon' ? chosen : system
  },
}
