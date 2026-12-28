// SPDX-License-Identifier: GPL-3.0-or-later
// The libraries the person can see, for the navigation and Home. Asked for
// when a person is chosen, and again when the page comes back into view.
import { api, type Card, type Library } from './api.ts'
import { LibrariesLoader } from './libraries.ts'
import { session } from './session.svelte.ts'

class Libraries {
  #list = $state<Library[]>([])
  #loaded = $state(false)
  #owner = $state<string | null>(null)
  #loader = new LibrariesLoader({
    currentToken: () => session.current?.token ?? null,
    fetch: (token) => api.libraries(token),
    onChange: (s) => {
      this.#list = s.list
      this.#loaded = s.loaded
      this.#owner = s.owner
    },
  })

  // A list is only ever shown to the person it was fetched for, even before
  // the effect calls load().
  get list(): Library[] {
    const token = session.current?.token ?? null
    return token !== null && token === this.#owner ? this.#list : []
  }

  get loaded(): boolean {
    const token = session.current?.token ?? null
    return token !== null && token === this.#owner && this.#loaded
  }

  load(force = false) {
    return this.#loader.load(force)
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
