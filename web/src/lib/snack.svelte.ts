// SPDX-License-Identifier: GPL-3.0-or-later
// The snackbar: a short line after an action, with at most one action of
// its own, such as Undo. It stays 4 s, longer while the pointer or the
// focus is on it (docs/18-web-interface.md, section 3).
export interface Snack {
  text: string
  action?: { label: string; run: () => void }
  id: number
}

class Snacks {
  current = $state<Snack | null>(null)
  #timer: ReturnType<typeof setTimeout> | undefined
  #n = 0

  show(text: string, action?: Snack['action']) {
    this.current = { text, action, id: ++this.#n }
    this.wait()
  }

  // wait starts the snackbar's time again, after the pointer or the focus
  // leaves it.
  wait() {
    clearTimeout(this.#timer)
    const id = this.current?.id
    this.#timer = setTimeout(() => {
      if (this.current?.id === id) this.current = null
    }, 4000)
  }

  hold() {
    clearTimeout(this.#timer)
  }

  hide() {
    clearTimeout(this.#timer)
    this.current = null
  }
}

export const snack = new Snacks()
