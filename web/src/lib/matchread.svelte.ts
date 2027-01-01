// SPDX-License-Identifier: GPL-3.0-or-later
// The match that an item of the review list has, read before anything can
// be done about it: a match saved without it would put nothing over the
// numbering and the offsets kept with it, and Undo would forget a match
// that was made by hand.
import { api, type MatchNow } from './api.ts'
import { matchProblem } from './reviewadmin.ts'

export class MatchRead {
  // The match, once it is read, and what went wrong where it was not.
  now = $state<MatchNow | null>(null)
  problem = $state('')
  #token: string
  #id: number

  constructor(token: string, id: number) {
    this.#token = token
    this.#id = id
  }

  async read(): Promise<void> {
    this.problem = ''
    try {
      this.now = await api.matchNow(this.#token, this.#id)
    } catch (e) {
      this.problem = matchProblem(e)
    }
  }
}
