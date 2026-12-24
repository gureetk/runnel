// SPDX-License-Identifier: GPL-3.0-or-later
// A browser's playback of one file (docs/05-playback.md, section 13): the
// server's two streams of fragmented MP4, each appended to its own source
// buffer of one media source. It keeps about 30 seconds ahead and then
// stops reading, seeks inside what it holds or asks again from the new
// place, swaps the audio stream alone, and asks once more for a stream that
// ended early.
import { ApiError } from '../api.ts'
import { covers, endAfter, startAfter } from './ranges.ts'
import { type } from './plan.ts'

export type Kind = 'video' | 'audio'

// Source is where one of the two streams comes from.
export interface Source {
  kind: Kind
  open: (startMs: number, signal: AbortSignal) => Promise<Response>
}

export type Failure =
  // The browser could not take or decode what it was sent: the page asks for
  // something else.
  | { why: 'decode'; track: Kind | null }
  // A new track is of another codec and the browser cannot change a source
  // buffer's: the page starts again, from where it was.
  | { why: 'remake' }
  // The server refused, or a stream failed twice.
  | { why: 'stream'; track: Kind; error: ApiError }

export interface Events {
  // ready: the playback is at its place, and playing if the browser let it.
  ready: () => void
  // loading: whether a start, a seek or a change of track is under way.
  loading: (on: boolean) => void
  fail: (f: Failure) => void
  // header is what a stream's answer says beside its media.
  header: (track: Kind, h: Headers) => void
}

const ahead = 30 // seconds kept in front of the position (P8)
const behind = 30 // seconds kept behind it, for a short step back
const early = 5 // seconds before the end at which a clean end is not the end
const patience = 25_000 // milliseconds a start waits for its first media

type Media = typeof MediaSource

// mediaSource is what this browser has to feed a video element with: Media
// Source Extensions, or on an iPhone ManagedMediaSource (D39).
export function mediaSource(): { make: () => MediaSource; can: (t: string) => boolean; managed: boolean } | null {
  const w = window as unknown as { MediaSource?: Media; ManagedMediaSource?: Media }
  const M = w.MediaSource ?? w.ManagedMediaSource
  if (!M) return null
  return { make: () => new M(), can: (t) => M.isTypeSupported(t), managed: !w.MediaSource }
}

interface Feed {
  source: Source
  buffer: SourceBuffer | null
  mime: string
  control: AbortController | null
  // turn says which request is the current one: what an older one brings is
  // dropped.
  turn: number
  done: boolean
  retried: boolean
  // queue puts the buffer's operations one behind another.
  queue: Promise<unknown>
  bytes: number
}

export class Engine {
  #video: HTMLVideoElement
  #events: Events
  #media: NonNullable<ReturnType<typeof mediaSource>>
  #source: MediaSource
  #url: string
  #open: Promise<void>
  #feeds = new Map<Kind, Feed>()
  #duration: number
  // at is the place a start or a seek is on its way to, or null: what is
  // held ahead is counted from it until the element is there.
  #at: number | null = null
  #turn = 0
  #gone = false
  #timer: ReturnType<typeof setInterval>
  // stuck counts how long the element has been seeking to a place it holds.
  #stuck = 0

  constructor(video: HTMLVideoElement, durationMs: number, sources: Source[], events: Events) {
    this.#video = video
    this.#events = events
    this.#duration = durationMs / 1000
    this.#media = mediaSource()!
    this.#source = this.#media.make()
    if (this.#media.managed) video.disableRemotePlayback = true
    this.#open = new Promise((resolve) => this.#source.addEventListener('sourceopen', () => resolve(), { once: true }))
    this.#url = URL.createObjectURL(this.#source)
    video.src = this.#url
    for (const s of sources) this.#feeds.set(s.kind, { source: s, buffer: null, mime: '', control: null, turn: 0, done: false, retried: false, queue: Promise.resolve(), bytes: 0 })
    video.addEventListener('error', this.#broken)
    this.#timer = setInterval(() => {
      this.#nudge()
      this.#tidy()
    }, 500)
  }

  // nudge ends a seek that does not end by itself though what it goes to is
  // held: WebKitGTK 2.52 was seen to stay seeking after a seek made as the
  // first media arrived, until the position was set again.
  #nudge() {
    const v = this.#video
    this.#stuck = v.seeking && this.#at === null && covers(v.buffered, v.currentTime) ? this.#stuck + 1 : 0
    if (this.#stuck < 2) return
    this.#stuck = 0
    v.currentTime = v.currentTime
  }

  #broken = () => {
    // A media element's error ends the media source: only a new one can go on.
    if (!this.#gone && this.#video.error) this.#fail({ why: 'decode', track: null })
  }

  #fail(f: Failure) {
    if (this.#gone) return
    this.#stopAll()
    this.#events.loading(false)
    this.#events.fail(f)
  }

  destroy() {
    if (this.#gone) return
    this.#gone = true
    clearInterval(this.#timer)
    this.#stopAll()
    this.#video.removeEventListener('error', this.#broken)
    this.#video.removeAttribute('src')
    this.#video.load()
    URL.revokeObjectURL(this.#url)
  }

  #stopAll() {
    this.#turn++
    for (const f of this.#feeds.values()) this.#stop(f)
  }

  #stop(f: Feed) {
    f.turn++
    f.control?.abort()
    f.control = null
  }

  // bytes is how much media has been received, both streams together.
  get bytes() {
    return [...this.#feeds.values()].reduce((n, f) => n + f.bytes, 0)
  }

  // start loads the file and plays from a place in seconds: from the keyframe
  // the streams start at, or with exact from the place itself, for a playback
  // that is made again while it runs.
  async start(at: number, exact = false) {
    this.#load(at, [...this.#feeds.values()], false, exact)
  }

  // seek moves to a place: inside what is held, at once and exactly; outside
  // it, by new requests, from the keyframe the streams start at.
  seek(to: number) {
    const t = Math.max(0, Math.min(to, this.#duration - 0.5))
    if (this.#at === null && covers(this.#video.buffered, t)) {
      this.#video.currentTime = t
      return
    }
    this.#load(t, [...this.#feeds.values()])
  }

  // setAudio replaces the audio stream only: the video goes on.
  setAudio(source: Source) {
    const f = this.#feeds.get('audio')
    if (!f) return
    f.source = source
    // A start or a seek under way is done again whole, with the new track.
    if (this.#at !== null) this.#load(this.#at, [...this.#feeds.values()])
    else this.#load(this.#video.currentTime, [f], true)
  }

  // load asks for the streams from a place and takes the element there.
  async #load(at: number, feeds: Feed[], switching = false, exact = false) {
    const turn = ++this.#turn
    const stale = () => this.#gone || turn !== this.#turn
    this.#events.loading(true)
    this.#at = at
    // A load that replaces one that had not finished takes its streams with
    // it: an older start or seek is done again with this one.
    const all = [...this.#feeds.values()]
    for (const f of switching ? feeds : all) this.#stop(f)
    try {
      await this.#open
      if (stale()) return
      if (this.#source.readyState === 'open' && !switching && this.#source.duration !== this.#duration) this.#source.duration = this.#duration
      for (const f of feeds) {
        f.done = false
        f.retried = false
        if (f.buffer) await this.#clear(f)
      }
      if (stale()) return
      const answers = await Promise.all(feeds.map((f) => this.#ask(f, at)))
      if (stale() || answers.some((a) => !a)) return
      // The source buffers are made before anything is appended: a browser
      // refuses a second one once the element has a picture.
      for (let i = 0; i < feeds.length; i++) if (!this.#prepare(feeds[i], answers[i]!)) return
      for (let i = 0; i < feeds.length; i++) this.#pump(feeds[i], answers[i]!, feeds[i].turn)
      const from = await this.#arrived(at, stale)
      if (stale()) return
      if (from === null) {
        this.#fail({ why: 'stream', track: 'video', error: new ApiError(0, 'stalled', 'The stream sent nothing.') })
        return
      }
      this.#at = null
      // A change of audio leaves the place as it is, unless the new track's
      // stream starts after it.
      if (!switching) this.#video.currentTime = exact ? Math.max(from, at) : from
      else if (from > this.#video.currentTime) this.#video.currentTime = from
      this.#events.loading(false)
      this.#events.ready()
    } catch (e) {
      if (stale()) return
      this.#fail({ why: 'stream', track: 'video', error: e instanceof ApiError ? e : new ApiError(0, 'unreachable', String(e)) })
    }
  }

  // arrived waits for the streams to hold the place, and gives the second to
  // start from: the keyframe the streams begin at, or for a place inside what
  // they hold, the place itself.
  async #arrived(at: number, stale: () => boolean): Promise<number | null> {
    const until = Date.now() + patience
    while (!stale()) {
      const b = this.#video.buffered
      const want = Math.min(at + 0.25, this.#duration - 0.25)
      const end = endAfter(b, at)
      if (end !== null && end >= want) {
        const start = startAfter(b, at)!
        // The streams begin at or before the place: the element starts where
        // both have arrived, which for a seek is the keyframe (rule 1).
        return Math.max(start, 0)
      }
      if (Date.now() > until) return null
      await new Promise((r) => setTimeout(r, 20))
    }
    return null
  }

  // ask sends one stream's request. A server busy starting another playback
  // is asked once more (docs/10-clients.md, section 3, rule 11).
  async #ask(f: Feed, at: number): Promise<Response | null> {
    const turn = f.turn
    const control = new AbortController()
    f.control = control
    const ask = () => f.source.open(Math.max(0, Math.round(at * 1000)), control.signal)
    try {
      try {
        return await ask()
      } catch (e) {
        if (!(e instanceof ApiError && e.busy?.reason === 'starting')) throw e
        await new Promise((r) => setTimeout(r, (e.retryAfter ?? 5) * 1000))
        if (turn !== f.turn) return null
        return await ask()
      }
    } catch (e) {
      if (turn !== f.turn || control.signal.aborted) return null
      this.#fail({ why: 'stream', track: f.source.kind, error: e instanceof ApiError ? e : new ApiError(0, 'unreachable', 'The server could not be reached.') })
      return null
    }
  }

  // prepare makes the stream's source buffer, or changes its type.
  #prepare(f: Feed, res: Response): boolean {
    this.#events.header(f.source.kind, res.headers)
    const mime = type(f.source.kind, res.headers.get('X-Runnel-Codecs') ?? '')
    try {
      if (!f.buffer) {
        f.buffer = this.#source.addSourceBuffer(mime)
        const buffer = f.buffer
        buffer.addEventListener('error', () => {
          if (!this.#gone && f.buffer === buffer) this.#fail({ why: 'decode', track: f.source.kind })
        })
      } else if (f.mime !== mime) {
        // WebKitGTK 2.52 has no changeType.
        if (typeof f.buffer.changeType !== 'function') {
          this.#fail({ why: 'remake' })
          return false
        }
        f.buffer.changeType(mime)
      }
      f.mime = mime
      f.buffer.timestampOffset = -Number(res.headers.get('X-Runnel-Offset-Ms') ?? 0) / 1000
      return true
    } catch {
      this.#fail({ why: 'decode', track: f.source.kind })
      return false
    }
  }

  // run does one thing with a feed's buffer after the ones before it.
  #run(f: Feed, act: (b: SourceBuffer) => void): Promise<void> {
    const next = f.queue.then(
      () =>
        new Promise<void>((resolve, reject) => {
          const b = f.buffer
          if (!b || this.#gone) return resolve()
          const end = () => {
            b.removeEventListener('updateend', end)
            resolve()
          }
          b.addEventListener('updateend', end)
          try {
            act(b)
            if (!b.updating) end()
          } catch (e) {
            b.removeEventListener('updateend', end)
            reject(e)
          }
        }),
    )
    f.queue = next.catch(() => {})
    return next
  }

  // clear empties a buffer and forgets what was left of an append, for a
  // stream that starts anew.
  async #clear(f: Feed) {
    await this.#run(f, (b) => {
      if (this.#source.readyState === 'open') b.abort()
    })
    await this.#run(f, (b) => {
      if (b.buffered.length) b.remove(0, Infinity)
    })
  }

  async #append(f: Feed, data: Uint8Array<ArrayBuffer>, turn: number) {
    for (let tries = 0; ; tries++) {
      if (turn !== f.turn) return
      try {
        await this.#run(f, (b) => b.appendBuffer(data))
        return
      } catch (e) {
        // A full buffer makes room behind the position and tries again.
        if (!(e instanceof DOMException && e.name === 'QuotaExceededError') || tries > 20) throw e
        await this.#run(f, (b) => {
          const to = this.#video.currentTime - 5
          if (b.buffered.length && b.buffered.start(0) < to) b.remove(0, to)
        })
        await new Promise((r) => setTimeout(r, 500))
      }
    }
  }

  // held is how many seconds the buffer holds in front of the position.
  #held(f: Feed): number {
    const b = f.buffer
    if (!b) return 0
    const at = this.#at ?? this.#video.currentTime
    const end = endAfter(b.buffered, at)
    return end === null ? 0 : end - at
  }

  // pump reads one stream into its buffer until it ends or is replaced.
  async #pump(f: Feed, res: Response, turn: number) {
    const reader = res.body!.getReader()
    let appended = false
    try {
      for (;;) {
        while (turn === f.turn && this.#held(f) > ahead) await new Promise((r) => setTimeout(r, 250))
        if (turn !== f.turn) break
        const { value, done } = await reader.read()
        if (turn !== f.turn) break
        if (done) {
          if (this.#short(f)) throw new Error('ended early')
          f.done = true
          this.#finish()
          return
        }
        f.bytes += value.length
        await this.#append(f, value as Uint8Array<ArrayBuffer>, turn)
        appended = true
      }
    } catch (e) {
      if (turn !== f.turn || this.#gone) return
      if (this.#video.error) return
      if (e instanceof DOMException && (e.name === 'InvalidStateError' || e.name === 'NotSupportedError')) {
        this.#fail({ why: 'decode', track: f.source.kind })
        return
      }
      this.#again(f, appended)
      return
    }
    reader.cancel().catch(() => {})
  }

  // short says whether a stream that ended cleanly did so before the file's
  // end, which is not taken for the end (rule 10).
  #short(f: Feed): boolean {
    const b = f.buffer?.buffered
    return !!b && b.length > 0 && b.end(b.length - 1) < this.#duration - early
  }

  // again asks once more for a stream that ended early, from where its buffer
  // ends. One that brings nothing again has failed.
  async #again(f: Feed, progressed: boolean) {
    if (this.#at !== null) {
      // The stream of a start or a seek failed before it got anywhere.
      if (f.retried) return this.#fail({ why: 'stream', track: f.source.kind, error: new ApiError(0, 'cut', 'The stream ended early.') })
      f.retried = true
      return this.#resume(f, this.#at)
    }
    if (f.retried && !progressed) {
      return this.#fail({ why: 'stream', track: f.source.kind, error: new ApiError(0, 'cut', 'The stream ended early.') })
    }
    f.retried = true
    const b = f.buffer
    const end = b ? endAfter(b.buffered, this.#video.currentTime) : null
    return this.#resume(f, end ?? this.#video.currentTime)
  }

  async #resume(f: Feed, at: number) {
    const turn = f.turn
    const res = await this.#ask(f, at)
    if (!res || turn !== f.turn) return
    // What was left of an append in pieces is dropped before the new stream.
    await this.#run(f, (b) => {
      if (this.#source.readyState === 'open') b.abort()
    })
    if (turn !== f.turn || !this.#prepare(f, res)) return
    this.#pump(f, res, turn)
  }

  // finish ends the media source once both streams have reached the end.
  async #finish() {
    for (const f of this.#feeds.values()) if (!f.done) return
    await Promise.all([...this.#feeds.values()].map((f) => f.queue))
    if (this.#source.readyState === 'open' && [...this.#feeds.values()].every((f) => f.done && !f.buffer?.updating)) this.#source.endOfStream()
  }

  // tidy drops what lies far behind the position.
  #tidy() {
    if (this.#at !== null) return
    const to = this.#video.currentTime - behind
    for (const f of this.#feeds.values()) {
      const b = f.buffer
      if (!b || b.updating || !b.buffered.length || b.buffered.start(0) > to - behind) continue
      this.#run(f, (b) => b.remove(0, to)).catch(() => {})
    }
  }
}
