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
  transcode: { state: 'warming' | 'held' | 'streaming'; v: string; depth: number; encoder: string; memory: number } | null
}

// how says how a playback is played: "Played as it is", "Re-encoded ·
// HEVC 10-bit", "Getting ready · HEVC 10-bit" while it warms up.
export function how(s: Pick<Session, 'transcode'>): { label: string; tone: 'ok' | 'warn' } {
  const t = s.transcode
  if (!t) return { label: 'Played as it is', tone: 'ok' }
  const codec = `${t.v === 'hevc' ? 'HEVC' : t.v === 'h264' ? 'H.264' : t.v.toUpperCase()} ${t.depth}-bit`
  return { label: t.state === 'streaming' ? `Re-encoded · ${codec}` : `Getting ready · ${codec}`, tone: 'warn' }
}

// count with a thousands separator.
export function n(x: number): string {
  return nf.format(x)
}
