// SPDX-License-Identifier: GPL-3.0-or-later
// The words of the administration pages (docs/18-web-interface.md, section
// 5): how long the server has been up, memory, a task and a playback as an
// admin reads them. Pure, so that it is tested without a browser.

export { adminPages } from './adminpages.ts'

const nf = new Intl.NumberFormat('en-GB')

// uptime is "up 6 days", "up 3 h", "up 12 min".
export function uptime(startedAt: number, now: number = Date.now()): string {
  const min = Math.max(0, Math.floor((now - startedAt) / 60_000))
  if (min < 60) return `up ${min} min`
  const h = Math.floor(min / 60)
  if (h < 48) return `up ${h} h`
  return `up ${Math.floor(h / 24)} days`
}

// mb is a size in MB as 02-architecture.md's memory budget counts them
// (2^20 bytes): "24 MB", "18.4 MB" under 100.
export function mb(bytes: number): string {
  const v = bytes / 1_048_576
  return v >= 100 ? nf.format(Math.round(v)) : (Math.round(v * 10) / 10).toLocaleString('en-GB')
}

// ago is "Started 2 min ago" without its verb: "just now", "2 min ago",
// "3 h ago", or the day.
export function ago(at: number, now: number = Date.now()): string {
  const min = Math.floor((now - at) / 60_000)
  if (min < 1) return 'just now'
  if (min < 60) return `${min} min ago`
  const h = Math.floor(min / 60)
  if (h < 24) return `${h} h ago`
  return new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })
}

// position is a point in a film as a player shows it: "8:38", "1:04:10".
export function position(ms: number): string {
  const s = Math.floor(ms / 1000)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

export interface Task {
  kind: string
  library_id: number | null
  state: 'running' | 'queued' | 'paused' | 'failed'
  paused_by: 'playback' | 'provider' | null
  done: number
  total: number
  failed: number
  error: string | null
  since: number
}

// The kinds of background work (docs/06-library-and-metadata.md, section 9).
const kinds: Record<string, string> = {
  probe: 'Read new files',
  match: 'Match',
  fetch: 'Fetch details',
  image: 'Make pictures',
  sidecar: 'Prepare audio for a browser',
  import: 'Import from Jellyfin',
  anime: 'Update the anime lists',
  extract: 'Subtitles and fonts for a browser',
}

// taskName is "Fetch details · Films".
export function taskName(t: Pick<Task, 'kind' | 'library_id'>, library: (id: number) => string | undefined): string {
  const what = kinds[t.kind] ?? t.kind
  const lib = t.library_id === null ? undefined : library(t.library_id)
  return lib ? `${what} · ${lib}` : what
}

// taskLine is the line under a task's name: why it waits, or when it began.
export function taskLine(t: Pick<Task, 'state' | 'paused_by' | 'since'>, now: number = Date.now()): string {
  if (t.state === 'paused') return t.paused_by === 'provider' ? 'Waiting: TMDB asked to slow down' : 'Waiting while something plays'
  return `Since ${ago(t.since, now)}`
}

export const taskStates: Record<Task['state'], { label: string; tone: 'busy' | 'plain' | 'error' }> = {
  running: { label: 'Running', tone: 'busy' },
  queued: { label: 'Queued', tone: 'plain' },
  paused: { label: 'Paused', tone: 'plain' },
  failed: { label: 'Failed', tone: 'error' },
}

// taskState is how a task's state reads. One this page does not know reads
// plainly (D61).
export const taskState = (s: Task['state']) => taskStates[s] ?? { label: 'Waiting', tone: 'plain' as const }

// progress says how far a task has come: "1,108 of 1,790", or what is left
// while it waits.
export function progress(t: Pick<Task, 'state' | 'done' | 'total'>): string {
  if (t.state === 'paused' || t.state === 'queued') return `${nf.format(Math.max(0, t.total - t.done))} left`
  return `${nf.format(t.done)} of ${nf.format(t.total)}`
}

export interface Session {
  session: string
  user: { id: number | null; name: string }
  device: { name: string; client: string }
  item: { id: number; title: string } | null
  state: string | null
  position_ms: number | null
  mode: string
  started_in_ms: number | null
  transcode: {
    state: 'warming' | 'held' | 'streaming'
    v: string
    depth: number
    encoder: string
    memory: number
    // speed is the media it moved a second over 10 s, null until then;
    // behind is a stream the machine does not keep up with (D76).
    speed?: number | null
    behind?: boolean
  } | null
}

// how says how a playback is played: "Played as it is", "Re-encoded ·
// HEVC 10-bit", "Getting ready · HEVC 10-bit" while it warms up. A stream
// falling behind has the error's tone, apart from every other re-encoding.
export function how(s: Pick<Session, 'transcode'>): { label: string; tone: 'ok' | 'warn' | 'error' } {
  const t = s.transcode
  if (!t) return { label: 'Played as it is', tone: 'ok' }
  const codec = `${t.v === 'hevc' ? 'HEVC' : t.v === 'h264' ? 'H.264' : t.v.toUpperCase()} ${t.depth}-bit`
  if (t.state !== 'streaming') return { label: `Getting ready · ${codec}`, tone: 'warn' }
  if (t.behind) return { label: `Re-encoded · ${codec} · falling behind`, tone: 'error' }
  return { label: `Re-encoded · ${codec}`, tone: 'warn' }
}

// speed is how fast a stream is re-encoded, against the playing of it:
// "1.4× real time", or "" while it is not known. It is what the stream has
// moved lately, so a player that is paused or well ahead brings it down.
export function speed(s: Pick<Session, 'transcode'>): string {
  const x = s.transcode?.speed
  return typeof x === 'number' ? `${x.toLocaleString('en-GB', { maximumFractionDigits: 2 })}× real time` : ''
}

// encoders names the encoders at work, each once, with how many streams it
// encodes when more than one, in the order they first come: "libx264 ×7,
// hevc_vaapi".
export function encoders(names: string[]): string {
  const count = new Map<string, number>()
  for (const e of names) count.set(e, (count.get(e) ?? 0) + 1)
  return [...count].map(([e, k]) => (k > 1 ? `${e} ×${k}` : e)).join(', ')
}

// full says why the server would refuse another re-encoding now, from
// in_use.full of GET /admin/stats (04-api.md, section 7.3): "" while it
// would take one.
export function full(reason: string | null): string {
  switch (reason) {
    case null:
    case '':
      return ''
    case 'slots':
      return 'No room for another'
    case 'memory':
      return 'No memory for another'
    case 'starting':
      return 'One is starting'
    case 'behind':
      return 'A stream is falling behind'
    case 'cpu':
      return 'No processor time for another'
    default:
      return 'No room for another'
  }
}

// count with a thousands separator.
export function n(x: number): string {
  return nf.format(x)
}
