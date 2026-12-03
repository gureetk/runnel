// SPDX-License-Identifier: GPL-3.0-or-later
// The arrow keys within a row or a grid of cards (docs/18-web-interface.md,
// section 4): Left and Right move to the card beside, and in a grid Up and
// Down to the card above or below, by where the cards are drawn. Tab still
// moves through every card, so nothing is out of reach without arrows.

export interface ArrowOptions {
  grid?: boolean
  // edge is told when a key would leave the grid upwards from its first
  // line, so that a page can take the focus back, as search does.
  edge?: (key: 'ArrowUp') => boolean
}

function cards(list: HTMLElement): HTMLElement[] {
  return [...list.querySelectorAll<HTMLElement>('[data-card]')]
}

export function arrows(list: HTMLElement, opts: ArrowOptions = {}) {
  let o = opts
  function key(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    const all = cards(list)
    const here = (e.target as HTMLElement).closest<HTMLElement>('[data-card]')
    const i = here ? all.indexOf(here) : -1
    if (i < 0) return
    let next = -1
    if (e.key === 'ArrowRight') next = i + 1
    else if (e.key === 'ArrowLeft') next = i - 1
    else if (o.grid && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      const r = here!.getBoundingClientRect()
      const down = e.key === 'ArrowDown'
      const line = all.filter((c) => {
        const t = c.getBoundingClientRect().top
        return down ? t > r.top + 1 : t < r.top - 1
      })
      if (!line.length) {
        if (!down && o.edge?.('ArrowUp')) e.preventDefault()
        return
      }
      // The nearest line in that direction, and in it the nearest card.
      const top = down ? Math.min(...line.map((c) => c.getBoundingClientRect().top)) : Math.max(...line.map((c) => c.getBoundingClientRect().top))
      const row = line.filter((c) => Math.abs(c.getBoundingClientRect().top - top) < 1)
      const x = r.left
      row.sort((a, b) => Math.abs(a.getBoundingClientRect().left - x) - Math.abs(b.getBoundingClientRect().left - x))
      next = all.indexOf(row[0])
    } else if (e.key === 'Home' && !o.grid) next = 0
    else if (e.key === 'End' && !o.grid) next = all.length - 1
    else return
    if (next < 0 || next >= all.length) return
    e.preventDefault()
    all[next].focus()
    all[next].scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }
  list.addEventListener('keydown', key)
  return {
    update(n: ArrowOptions) {
      o = n
    },
    destroy() {
      list.removeEventListener('keydown', key)
    },
  }
}
