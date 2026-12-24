// SPDX-License-Identifier: GPL-3.0-or-later
// A playback's progress reports (docs/04-api.md, section 7.6;
// docs/10-clients.md, section 3, rule 12): nothing before the player has
// reached the place it starts from, each report numbered from 1, one at
// once on a pause, a resume, a seek and the stop, and one every 10 seconds
// while it plays. Pure but for what it is given, so that it is tested
// without a browser.
import type { ProgressReport } from '../api.ts'

// Now is what a report says of the playback at the moment it is made.
export interface Now {
  item_id: number
  file_id: number
  position_ms: number
  mode: 'remux' | 'transcode'
  audio_idx: number | null
  sub_idx: number | null
  dropped_frames?: number
  warmed?: boolean
}

export const every = 10_000

export class Reporter {
  #session: string
  #now: () => Now
  #send: (r: ProgressReport, keepalive: boolean) => Promise<unknown>
  #clock: () => number
  #seq = 0
  #last = 0
  #begun = false
  #stopped = false

  constructor(session: string, now: () => Now, send: (r: ProgressReport, keepalive: boolean) => Promise<unknown>, clock: () => number = () => Date.now()) {
    this.#session = session
    this.#now = now
    this.#send = send
    this.#clock = clock
  }

  #report(state: ProgressReport['state'], more: Partial<ProgressReport> = {}, keepalive = false) {
    const { dropped_frames: _dropped, warmed: _warmed, ...n } = this.#now()
    this.#last = this.#clock()
    // A report that is lost is made up for by the next one.
    void this.#send({ session: this.#session, seq: ++this.#seq, ...n, position_ms: Math.max(0, Math.round(n.position_ms)), state, ...more }, keepalive).catch(() => {})
  }

  #stats() {
    const n = this.#now()
    return { decoder: 'browser', dropped_frames: n.dropped_frames, warmed: n.warmed }
  }

  get begun() {
    return this.#begun
  }

  // begin is the first report, once the playback has reached its place and
  // plays.
  begin(timings: ProgressReport['timings'], paused = false) {
    if (this.#begun || this.#stopped) return
    this.#begun = true
    this.#report(paused ? 'paused' : 'playing', { timings, stats: this.#stats() })
  }

  // change reports a pause, a resume or a seek at once.
  change(paused: boolean) {
    if (!this.#begun || this.#stopped) return
    this.#report(paused ? 'paused' : 'playing')
  }

  // tick is called often while the playback runs, and reports when 10
  // seconds have passed since the last report.
  tick(paused: boolean) {
    if (!this.#begun || this.#stopped || paused) return
    if (this.#clock() - this.#last >= every) this.#report('playing')
  }

  // stop ends the playback's reports. keepalive sends one that outlives a
  // page that is closed.
  stop(keepalive = false) {
    if (this.#stopped) return
    this.#stopped = true
    if (this.#begun) this.#report('stopped', { stats: this.#stats() }, keepalive)
  }
}
