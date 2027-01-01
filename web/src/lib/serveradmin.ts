// SPDX-License-Identifier: GPL-3.0-or-later
// The words of Playback and About for admins (docs/18-web-interface.md,
// section 5): what the server encodes, its limits, the start-time log, the
// metadata key and the anime files. Pure, so that it is tested without a
// browser.
import type { AnimeFile, Encoders, PlayRow, Settings, Stats, UpdateState } from './api.ts'
import { n } from './admin.ts'
import { day } from './words.ts'

type Encoder = Encoders['encoders'][number]

// codecName is the codec as a person writes it.
export const codecName = (v: Encoder['v']): string => ({ hevc: 'HEVC', h264: 'H.264', vp9: 'VP9', av1: 'AV1' })[v]

// target is "HEVC, 10-bit", "VP9, 8-bit" or "H.264", which has one depth.
export const target = (r: Encoder): string => (r.v === 'h264' ? codecName(r.v) : `${codecName(r.v)}, ${r.depth}-bit`)

// encoderHow is "Hardware (VAAPI)", "Hardware" or "Software".
export const encoderHow = (r: Encoder): string =>
  r.how === 'software' ? 'Software' : /_vaapi$/.test(r.encoder) ? 'Hardware (VAAPI)' : 'Hardware'

// limits are the three limits, each with what it means and what sets it
// (02-architecture.md, section 6; 05-playback.md, section 4.4). Memory is in
// MB of 2^20 bytes, as RUNNEL_FFMPEG_MAX_RSS_MB counts it.
export function limits(l: Stats['limits']): { label: string; value: string; line: string }[] {
  return [
    l.slots_auto
      ? {
          label: 'Streams re-encoded at once',
          value: `Up to ${n(l.slots)}`,
          line: 'As many as the machine keeps up with, by figures that are a proposal, to be confirmed on real hardware. Another is refused as busy within 10 seconds of one starting, while a stream falls behind, or while memory or the processors have no room, unless the device asking has a stream running, which it then replaces. A number set by RUNNEL_TRANSCODE_SLOTS fixes it.',
        }
      : {
          label: 'Streams re-encoded at once',
          value: n(l.slots),
          line: 'Another is refused as busy, unless the device asking has a stream running, which it then replaces. Set by RUNNEL_TRANSCODE_SLOTS.',
        },
    {
      label: 'Warm-ups held',
      value: n(l.warmups),
      line: 'A re-encoding begun as a device gets ready to play, held until Play. It takes a slot, which a stream that needs one takes back.',
    },
    {
      label: 'Memory for one encoder',
      value: `${n(Math.round(l.child_memory / 1_048_576))} MB`,
      line: 'An encoder above it is stopped and its stream ends. Memory on the GPU is not counted. Set by RUNNEL_FFMPEG_MAX_RSS_MB.',
    },
  ]
}

// howPlayed is "As it is", "Re-encoded, warm", "Re-encoded, cold", or the
// same with "audio from a sidecar", or "Video copied".
export function howPlayed(r: Pick<PlayRow, 'mode' | 'warmed'>): string {
  switch (r.mode) {
    case 'direct':
      return 'As it is'
    case 'remux':
      return 'Video copied'
    case 'transcode':
      return r.warmed ? 'Re-encoded, warm' : 'Re-encoded, cold'
    case 'sidecar':
      return r.warmed ? 'Re-encoded, warm, audio from a sidecar' : 'Re-encoded, cold, audio from a sidecar'
    default:
      return r.mode
  }
}

// wrong is what went wrong: a pill's label with its tone, and why. A
// playback that started has no label, and a why only where another encoder
// failed first; null is nothing wrong. An outcome this page does not know
// reads plainly (D61).
export function wrong(r: Pick<PlayRow, 'outcome' | 'reason' | 'tried'>): { label: string; tone: 'warn' | 'error'; why: string } | null {
  switch (r.outcome) {
    case 'played':
    case 'fell_back':
      return r.tried.length ? { label: '', tone: 'warn', why: 'After another encoder failed' } : null
    case 'start_failed':
      return { label: 'Did not start', tone: 'error', why: r.reason === 'unavailable' ? 'The file could not be opened' : 'ffmpeg failed' }
    case 'busy':
      return { label: 'Refused', tone: 'warn', why: refusals[r.reason ?? ''] ?? 'The server was busy' }
    case 'died':
      return { label: 'Broke off', tone: 'error', why: r.reason === 'memory' ? 'ffmpeg took too much memory' : 'ffmpeg failed' }
    default:
      return { label: 'Something went wrong', tone: 'error', why: '' }
  }
}

const refusals: Record<string, string> = {
  slots: 'Every slot was in use',
  memory: 'There was no memory for another',
  cpu: 'There was no processor time for another',
  behind: 'A stream was falling behind',
  starting: 'Another was starting',
}

// said is what ffmpeg said of a row, one part for each time it ran.
export function said(r: Pick<PlayRow, 'tried' | 'error'>): { title: string; text: string }[] {
  const out = r.tried.map((t) => ({ title: t.decode ? `${t.encoder}, decoding in ${t.decode}` : t.encoder, text: t.error }))
  if (r.error) out.push({ title: 'What ffmpeg said', text: r.error })
  return out
}

// ms is "140 ms", "1.2 s", or a dash for a time the row does not carry.
export function ms(v: number | null | undefined): string {
  if (v === null || v === undefined) return '–'
  if (v < 1000) return `${n(Math.round(v))} ms`
  return `${(Math.round(v / 100) / 10).toLocaleString('en-GB')} s`
}

// median of the numbers given, or null for none.
export function median(values: (number | null | undefined)[]): number | null {
  const v = values.filter((x): x is number => typeof x === 'number').sort((a, b) => a - b)
  if (!v.length) return null
  const m = Math.floor(v.length / 2)
  return v.length % 2 ? v[m] : (v[m - 1] + v[m]) / 2
}

// today keeps the rows of the local day of now.
export function today(rows: PlayRow[], now: number = Date.now()): PlayRow[] {
  const d = new Date(now)
  const start = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  // To the next midnight: a day the clocks change is not 24 hours long.
  const end = new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1).getTime()
  return rows.filter((r) => r.at >= start && r.at < end)
}

// medians is today's line: "Today, 12 starts: 640 ms to the picture, the
// server's first byte in 140 ms", or that none started today. What went
// wrong is no start, and is left out.
export function medians(rows: PlayRow[], now: number = Date.now()): string {
  const t = today(rows, now).filter((r) => r.outcome === 'played')
  if (!t.length) return 'Nothing started today.'
  const total = median(t.map((r) => r.client_playing_ms))
  const first = median(t.map((r) => r.server_first_byte_ms))
  const parts = [`Today, ${n(t.length)} ${t.length === 1 ? 'start' : 'starts'}`]
  const medianParts: string[] = []
  if (total !== null) medianParts.push(`${ms(total)} from Play to the picture`)
  if (first !== null) medianParts.push(`the server's first byte in ${ms(first)}`)
  return medianParts.length ? `${parts[0]}. Medians: ${medianParts.join(', ')}.` : `${parts[0]}.`
}

// who is "ada · Living room TV", with the device or the client as named.
export function who(r: Pick<PlayRow, 'user' | 'device' | 'client'>): string {
  const name = r.user?.name ?? 'Someone removed'
  const on = r.device ?? r.client
  return on ? `${name} · ${on}` : name
}

// keyLine is the metadata key in words: "TMDB · ends in c41f · checked
// today", "TMDB refused it when asked today", or that none is set.
export function keyLine(k: Settings['tmdb_key'] | undefined, now: number = Date.now()): string {
  if (!k?.set) return 'No key: titles come from the files’ names.'
  const which = k.hint ? `TMDB · ends in ${k.hint}` : 'TMDB · a key is set'
  if (k.checked_at === null) return `${which} · not used yet`
  return k.ok === false ? `${which} · TMDB refused it when asked ${day(k.checked_at, new Date(now))}` : `${which} · checked ${day(k.checked_at, new Date(now))}`
}

// animeLine is what the server holds of an anime file: "Version 2026-48 ·
// 38,214 entries · read today", or that it has none yet, or its error.
export function animeLine(f: AnimeFile, now: number = Date.now()): string {
  const parts: string[] = []
  if (f.version) parts.push(`Version ${f.version}`)
  if (f.fetched_at !== null) parts.push(`${n(f.entries)} ${f.entries === 1 ? 'entry' : 'entries'}`, `read ${day(f.fetched_at, new Date(now))}`)
  else parts.push('Not downloaded yet')
  return parts.join(' · ')
}

// every is "at most once a day" or "at most once every 7 days".
export const every = (days: number): string => (days === 1 ? 'At most once a day' : `At most once every ${n(days)} days`)

// sourcePlace is a project's address without its scheme: "github.com/a/b".
export function sourcePlace(u: string): string {
  try {
    const x = new URL(u)
    return (x.host + x.pathname).replace(/\/$/, '')
  } catch {
    return u
  }
}

// updateLine is what the check for a newer release found, in words.
export function updateLine(u: UpdateState, now: number = Date.now()): string {
  if (!u.check) return 'The check for a newer release is off: RUNNEL_UPDATE_CHECK=off.'
  if (u.checked_at === null) return u.error ? `Not checked yet: ${u.error}.` : 'Not checked yet: the server asks GitHub five minutes after it starts.'
  const when = `checked ${day(u.checked_at, new Date(now))}`
  if (u.newer === true) return `${u.newest} is out · ${when}`
  if (u.newer === false) return `Up to date · ${when}`
  return u.newest ? `This build is not a release. The newest is ${u.newest} · ${when}` : `This build is not a release · ${when}`
}

// A part of a sentence: words, or a command, which is drawn whole.
export type Part = { text: string } | { code: string }

// isPrerelease says whether a server's version is a pre-release: its tag has
// a - part, before any build metadata (a hyphen after + does not make one),
// as the server reads its own version (docs/02-architecture.md, section 12.1).
export const isPrerelease = (version: string): boolean => /^v?\d+\.\d+\.\d+-/.test(version.split('+')[0])

// howToUpdate is what an admin does to update, as the server was
// installed (D46, D57): the server never replaces itself (D47). The install
// script takes full releases unless it is given --pre, so a server that runs
// a pre-release is updated with it (D66). A container whose compose file
// names a release in RUNNEL_VERSION stays on it until the line is changed,
// and one that runs a pre-release always does: latest never names one.
export function howToUpdate(install: UpdateState['install'], current = '', newest = ''): Part[] {
  const never = { text: ' The server never replaces itself.' }
  if (install === 'container') {
    const image = 'To update, start the container again from the newer image: with Runnel\'s compose file, '
    const tag: Part = newest ? { code: `RUNNEL_VERSION=${newest}` } : { text: 'the newer release\'s tag in RUNNEL_VERSION' }
    if (isPrerelease(current)) {
      return [{ text: `${image}set ` }, tag, { text: ' in the file .env beside it, then ' }, { code: 'docker compose up -d' }, { text: '.' }, never]
    }
    return [
      { text: image },
      { code: 'docker compose pull' },
      { text: ', then ' },
      { code: 'docker compose up -d' },
      { text: '. Where the file .env beside it names a release, set ' },
      tag,
      { text: ' there first.' },
      never,
    ]
  }
  if (isPrerelease(current)) {
    return [
      { text: 'To update, run ' },
      { code: 'deploy/install.sh --pre' },
      { text: ' again, as when Runnel was installed. This server runs a pre-release, and the script takes full releases only unless it is given ' },
      { code: '--pre' },
      { text: '.' },
      never,
    ]
  }
  return [{ text: 'To update, run ' }, { code: 'deploy/install.sh' }, { text: ' again, as when Runnel was installed.' }, never]
}

// sentence is the parts as plain words.
export function sentence(parts: Part[]): string {
  return parts.map((p) => ('code' in p ? p.code : p.text)).join('')
}
