// SPDX-License-Identifier: GPL-3.0-or-later
// The libraries the person can see, for the navigation and Home. Asked for
// when a person is chosen, and again when the page comes back into view.
import { api, type Card, type Library } from './api.ts'
import { session } from './session.svelte.ts'

class Libraries {
  list = $state<Library[]>([])
  loaded = $state(false)
  #for: string | null = null

  async load(force = false) {
    const p = session.current
    if (!p) {
      this.list = []
      this.loaded = false
      this.#for = null
      return
    }
    if (!force && this.#for === p.token) return
    this.#for = p.token
    try {
      const r = await api.libraries(p.token)
      if (this.#for === p.token) {
        this.list = r.libraries
        this.loaded = true
      }
    } catch {
      // The banner of the connection, or a sign-out, says what went wrong.
      // Without the libraries the navigation is empty and a library's page
      // blank, so they are asked for again shortly.
      if (this.#for === p.token) {
        this.#for = null
        setTimeout(() => this.load(), 3000)
      }
    }
  }

  // away says whether an item's folder is away: every item built from it is
  // then unavailable, whatever its own card says (docs/04-api.md, 4.1).
  away(c: Pick<Card, 'available' | 'library_id' | 'root_id'>): boolean {
    if (!c.available) return true
    if (c.root_id === undefined) return false
    const l = this.list.find((x) => x.id === c.library_id)
    return !!l && l.roots.some((r) => r.id === c.root_id && !r.available)
  }

  constructor() {
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') this.load(true)
    })
  }
}

export const libraries = new Libraries()
