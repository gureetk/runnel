// SPDX-License-Identifier: GPL-3.0-or-later
// The page's address, kept in step with the browser's: links among the
// page's own addresses, Back and Forward change it without a reload.
import { internal } from './router.ts'

class Location {
  path = $state(location.pathname)
  query = $state(new URLSearchParams(location.search))

  constructor() {
    addEventListener('popstate', () => this.#read())
    document.addEventListener('click', (e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
      const a = (e.target as Element | null)?.closest?.('a')
      if (!a || !a.href || a.target || a.hasAttribute('download')) return
      const url = new URL(a.href)
      if (!internal(url, location.origin)) return
      // A link within the page, such as "Skip to content", is the browser's.
      if (url.hash && url.pathname === location.pathname && url.search === location.search) return
      e.preventDefault()
      this.go(url.pathname + url.search + url.hash)
    })
  }

  #read() {
    this.path = location.pathname
    this.query = new URLSearchParams(location.search)
  }

  // go opens an address of the page's own; replace leaves no step in the
  // history, as for a page that sends the person on.
  go(href: string, opts: { replace?: boolean } = {}) {
    if (opts.replace) history.replaceState(null, '', href)
    else history.pushState(null, '', href)
    this.#read()
    window.scrollTo(0, 0)
  }
}

export const here = new Location()
