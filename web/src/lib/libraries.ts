// SPDX-License-Identifier: GPL-3.0-or-later
// The state of the libraries a person can see: never shown to a different
// person than the one they were fetched for, emptied on a switch before
// asking, and kept on screen while refreshing for the same person. Pure of
// Svelte, so that it is tested without a browser.
import type { Library } from './api.ts'

export interface LibrariesState {
  list: Library[]
  loaded: boolean
  owner: string | null
}

export interface LibrariesHost {
  currentToken: () => string | null
  fetch: (token: string) => Promise<{ libraries: Library[] }>
  onChange: (state: LibrariesState) => void
  retryMs?: number
}

export class LibrariesLoader {
  #list: Library[] = []
  #loaded = false
  #owner: string | null = null
  #asking: string | null = null
  #req = 0
  #timer: ReturnType<typeof setTimeout> | null = null
  #host: LibrariesHost

  constructor(host: LibrariesHost) {
    this.#host = host
  }

  #emit() {
    this.#host.onChange({ list: this.#list, loaded: this.#loaded, owner: this.#owner })
  }

  #cancelRetry() {
    if (this.#timer !== null) {
      clearTimeout(this.#timer)
      this.#timer = null
    }
  }

  #clear() {
    this.#cancelRetry()
    this.#req++
    this.#asking = null
    if (this.#list.length || this.#loaded || this.#owner !== null) {
      this.#list = []
      this.#loaded = false
      this.#owner = null
      this.#emit()
    }
  }

  list(): Library[] {
    const token = this.#host.currentToken()
    return token !== null && token === this.#owner ? this.#list : []
  }

  loaded(): boolean {
    const token = this.#host.currentToken()
    return token !== null && token === this.#owner && this.#loaded
  }

  async load(force = false): Promise<void> {
    const token = this.#host.currentToken()
    if (!token) {
      this.#clear()
      return
    }
    if (this.#owner !== token) {
      this.#list = []
      this.#loaded = false
      this.#owner = null
      this.#emit()
    }
    if (!force && this.#asking === token) return
    this.#cancelRetry()
    this.#asking = token
    const req = ++this.#req
    try {
      const r = await this.#host.fetch(token)
      if (this.#req === req && this.#host.currentToken() === token) {
        this.#list = r.libraries
        this.#loaded = true
        this.#owner = token
        this.#emit()
      }
    } catch {
      // The banner of the connection, or a sign-out, says what went wrong.
      // Without the libraries the navigation is empty and a library's page
      // blank, so they are asked for again shortly.
      if (this.#req === req && this.#host.currentToken() === token) {
        this.#asking = null
        this.#timer = setTimeout(() => {
          this.#timer = null
          void this.load()
        }, this.#host.retryMs ?? 3000)
      }
    }
  }
}
