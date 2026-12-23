// SPDX-License-Identifier: GPL-3.0-or-later
// The page's address, kept in step with the browser's: links among the
// page's own addresses, Back and Forward change it without a reload. Back
// and Forward also return to the place in the page.
import { internal } from './router.ts'

// A link of a page's content that was followed: its address, which of the
// links with that address it was, its cell where it is in a grid, and how far
// down the window it was.
interface Followed {
  href: string
  nth: number
  cell: number
  top: number
}

// A place left: how far the page was scrolled, and what was followed in it.
interface Place {
  y: number
  from: Followed | null
}

// How long a page gone back to is given to fetch what it shows.
const patience = 5000

class Location {
  path = $state(location.pathname)
  query = $state(new URLSearchParams(location.search))
  // moved says whether this tab has gone from one of the page's addresses
  // to another, so that Back on a page can go back within it.
  #moved = false
  // Each step of the history carries a number in its state, which its place
  // is kept under.
  #step = 0
  #places = new Map<number, Place>()
  #from: Followed | null = null
  #returning: AbortController | null = null

  constructor() {
    // The browser would scroll before the page has fetched what it shows.
    history.scrollRestoration = 'manual'
    this.#step = history.state?.step ?? 0
    history.replaceState({ step: this.#step }, '')
    addEventListener('popstate', () => this.#pop())
    document.addEventListener('click', (e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
      const a = (e.target as Element | null)?.closest?.('a')
      if (!a || !a.href || a.target || a.hasAttribute('download')) return
      const url = new URL(a.href)
      if (!internal(url, location.origin)) return
      // A link within the page, such as "Skip to content", is the browser's.
      if (url.hash && url.pathname === location.pathname && url.search === location.search) return
      e.preventDefault()
      this.#from = followed(a)
      this.go(url.pathname + url.search + url.hash)
    })
  }

  get moved(): boolean {
    return this.#moved
  }

  #read() {
    this.path = location.pathname
    this.query = new URLSearchParams(location.search)
  }

  // A step left without following a link, as by Forward, keeps the link
  // that has the focus.
  #leave() {
    this.#returning?.abort()
    this.#places.set(this.#step, { y: scrollY, from: this.#from ?? followed(document.activeElement?.closest('a') ?? null) })
    this.#from = null
  }

  // Back or Forward, or a link within the page, which makes a step of its
  // own with no number and is left to the browser.
  #pop() {
    const step: number | undefined = history.state?.step
    if (step === undefined) {
      this.#step = Date.now()
      history.replaceState({ step: this.#step }, '')
      this.#read()
      return
    }
    // Nothing has moved yet: what is on screen is the page being left.
    this.#leave()
    this.#step = step
    this.#read()
    this.#return(this.#places.get(step))
  }

  // return scrolls to a place left, once the page has fetched what it showed
  // again. What was followed is put back where it was in the window and takes
  // the focus, so that Tab goes on from there; the height of a page alone
  // would not do, since what a grid has not loaded yet is drawn a little
  // taller or shorter than what it has. The person's own scrolling, press or
  // key ends it.
  #return(place: Place | undefined) {
    window.scrollTo(0, 0)
    if (!place?.y && !place?.from) return
    const done = (this.#returning = new AbortController())
    for (const type of ['wheel', 'touchstart', 'pointerdown', 'keydown'])
      addEventListener(type, () => done.abort(), { signal: done.signal, capture: true, passive: true })
    const { y, from } = place
    const until = performance.now() + patience
    let near = false
    const look = () => {
      if (done.signal.aborted) return
      const link = from && linkOf(from)
      // A grid has a cell for every item from the start: going to it is
      // what loads its page.
      const anchor = link ?? (from && from.cell >= 0 ? cells()[from.cell] : null)
      if (anchor && from) window.scrollBy(0, anchor.getBoundingClientRect().top - from.top)
      else if (!near && document.documentElement.scrollHeight - innerHeight >= y) {
        window.scrollTo(0, y)
        near = true
      }
      // The link takes the focus as soon as it is there: at the end of a
      // page it may not get quite back to where it was.
      if (link && document.activeElement !== link) link.focus({ preventScroll: true })
      const there = from ? !!link && Math.abs(link.getBoundingClientRect().top - from.top) < 2 : near
      if (there || performance.now() > until) done.abort()
      else requestAnimationFrame(look)
    }
    requestAnimationFrame(look)
  }

  // go opens an address of the page's own; replace leaves no step in the
  // history, as for a page that sends the person on.
  go(href: string, opts: { replace?: boolean } = {}) {
    if (opts.replace) {
      this.#returning?.abort()
      history.replaceState({ step: this.#step }, '', href)
    } else {
      this.#leave()
      this.#step = Date.now()
      history.pushState({ step: this.#step }, '', href)
      this.#moved = true
    }
    this.#read()
    window.scrollTo(0, 0)
  }

  // back goes back a step, or Home when this tab opened here.
  back() {
    if (this.#moved) history.back()
    else this.go('/')
  }
}

// The links of the page's content with an address, and the cells of its grids.
const links = (href: string) => [...document.querySelectorAll<HTMLElement>(`main a[href="${CSS.escape(href)}"]`)]
const cells = () => [...document.querySelectorAll<HTMLElement>('main ul.grid > li')]
const linkOf = (f: Followed): HTMLElement | undefined => links(f.href)[f.nth]

// followed is what to remember of a link, when it is one of the content's.
function followed(a: Element | null): Followed | null {
  const href = a?.getAttribute('href')
  if (!a || !href || !a.closest('main')) return null
  const cell = a.closest('ul.grid > li')
  return {
    href,
    nth: links(href).indexOf(a as HTMLElement),
    cell: cell ? cells().indexOf(cell as HTMLElement) : -1,
    top: a.getBoundingClientRect().top,
  }
}

export const here = new Location()
