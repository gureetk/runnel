// SPDX-License-Identifier: GPL-3.0-or-later
// How the web interface says things: counts with separators, a library's
// kind and what it holds (docs/18-web-interface.md).
import { films, folder, library as libraryShape, shows, type Shape } from './icons.ts'
import type { AdminLibrary, Library } from './api.ts'

export const nf = new Intl.NumberFormat('en')

// count says "1 film", "1,284 films".
export function count(n: number, one: string, many: string): string {
  return `${nf.format(n)} ${n === 1 ? one : many}`
}

export function libraryCount(l: Pick<Library, 'kind' | 'items'>): string {
  switch (l.kind) {
    case 'movies':
      return count(l.items, 'film', 'films')
    case 'shows':
      return count(l.items, 'series', 'series')
    case 'videos':
      return count(l.items, 'video', 'videos')
  }
  return count(l.items, 'title', 'titles')
}

export function kindIcon(kind: Library['kind']): Shape {
  switch (kind) {
    case 'movies':
      return films
    case 'shows':
      return shows
    case 'videos':
      return folder
  }
  return libraryShape
}

// day says when a moment was, from now: "today", "yesterday", "on 27
// November", with the year when it is not this one.
export function day(at: number, now: Date = new Date()): string {
  const d = new Date(at)
  const start = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const days = Math.round((start(now) - start(d)) / 86_400_000)
  if (days === 0) return 'today'
  if (days === 1) return 'yesterday'
  const opts: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'long' }
  if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric'
  return 'on ' + d.toLocaleDateString('en-GB', opts)
}

// clock is a moment's time of day, "10:42".
export function clock(at: number): string {
  return new Date(at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
}

// entries says what a folder holds directly, as the folder browser lists it.
export function entries(n: number | null): string {
  if (n === null) return 'The server cannot read it'
  if (n === 0) return 'Empty'
  return n === 1 ? '1 file or folder' : `${nf.format(n)} files and folders`
}

// scanLine says where a library's scan is, in a sentence.
export function scanLine(l: Pick<AdminLibrary, 'name' | 'kind' | 'items' | 'scan' | 'roots'>): string {
  switch (l.scan.state) {
    case 'walking':
      return `${l.name} is being scanned: looking through its folders.`
    case 'probing':
      return `${l.name} is being scanned: ${nf.format(l.scan.done ?? 0)} of ${count(l.scan.total ?? 0, 'file', 'files')} read so far.`
    case 'failed': {
      const e = l.roots.find((r) => r.last_scan?.error)?.last_scan?.error
      return `${l.name} could not be scanned${e ? `: ${e}` : ''}.`
    }
  }
  return `${l.name} is scanned: it holds ${libraryCount(l)}.`
}

// tooMany is what is said after too many tries, by the seconds the server
// asks to wait: a minute for the tries of one address, and up to ten for
// those at one name from everywhere (docs/04-api.md, section 3.2).
export function tooMany(seconds: number | null): string {
  const minutes = Math.ceil((seconds ?? 60) / 60)
  return `Too many tries. Wait ${minutes > 1 ? `${minutes} minutes` : 'a minute'} and try again.`
}
