// SPDX-License-Identifier: GPL-3.0-or-later
// Whether the server answers. When a call finds it away, the page says so
// and asks again every few seconds; what is on screen stays.
import { api, hooks } from './api.ts'

class Connection {
  away = $state(false)
  #timer: ReturnType<typeof setTimeout> | null = null

  constructor() {
    hooks.reached = () => {
      this.away = false
      if (this.#timer) clearTimeout(this.#timer)
      this.#timer = null
    }
    hooks.unreachable = () => {
      this.away = true
      if (!this.#timer) this.#timer = setTimeout(() => this.retry(), 5000)
    }
  }

  // retry asks the server now.
  retry() {
    if (this.#timer) clearTimeout(this.#timer)
    this.#timer = null
    api.server().catch(() => {})
  }
}

export const connection = new Connection()
