// SPDX-License-Identifier: GPL-3.0-or-later
// The libraries the person can see, for the navigation and Home. Asked for
// when a person is chosen, and again when the page comes back into view.
import { api, type Library } from './api.ts'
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
    }
  }

  constructor() {
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') this.load(true)
    })
  }
}

export const libraries = new Libraries()
