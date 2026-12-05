// SPDX-License-Identifier: GPL-3.0-or-later
// A library's filters and sort, as its address carries them
// (docs/18-web-interface.md, section 1). Pure, so that it is tested without
// a browser.
import type { ItemsQuery, Library } from './api.ts'

export interface Filters {
  type: '' | 'movie' | 'series'
  unwatched: boolean
  genre: string
  sort: Sort
}

export const sorts = [
  { value: 'title', label: 'Title, A to Z', sort: 'title', order: 'asc' },
  { value: 'title-desc', label: 'Title, Z to A', sort: 'title', order: 'desc' },
  { value: 'added', label: 'Date added, newest first', sort: 'added', order: 'desc' },
  { value: 'added-asc', label: 'Date added, oldest first', sort: 'added', order: 'asc' },
  { value: 'date', label: 'Release date, newest first', sort: 'date', order: 'desc' },
  { value: 'date-asc', label: 'Release date, oldest first', sort: 'date', order: 'asc' },
  { value: 'rating', label: 'Rating, highest first', sort: 'rating', order: 'desc' },
] as const

export type Sort = (typeof sorts)[number]['value']

// The short names a sort chip shows: "Sort: Title".
const short: Record<string, string> = { title: 'Title', added: 'Date added', date: 'Release date', rating: 'Rating' }

export function sortText(s: Sort): string {
  const d = sorts.find((x) => x.value === s)!
  return `Sort: ${short[d.sort]}${d.value === 'title-desc' || d.value.endsWith('-asc') ? (d.sort === 'title' ? ', Z to A' : ', oldest first') : ''}`
}

// read takes the filters from an address's query; what it does not know it
// leaves at the default.
export function read(q: URLSearchParams, kind: Library['kind']): Filters {
  const t = q.get('type')
  const type = kind === 'mixed' && (t === 'movie' || t === 'series') ? t : ''
  const sort = q.get('sort') ?? 'title'
  const order = q.get('order')
  const match = sorts.find((s) => s.sort === sort && (order ? s.order === order : s.value === sort)) ?? sorts[0]
  return { type, unwatched: q.get('unwatched') === '1', genre: q.get('genre') ?? '', sort: match.value }
}

// write gives the query that carries the filters, leaving out defaults.
export function write(f: Filters): string {
  const q = new URLSearchParams()
  if (f.type) q.set('type', f.type)
  if (f.unwatched) q.set('unwatched', '1')
  if (f.genre) q.set('genre', f.genre)
  const s = sorts.find((x) => x.value === f.sort)!
  if (s.value !== 'title') {
    q.set('sort', s.sort)
    if (s.value !== s.sort) q.set('order', s.order)
  }
  const out = q.toString()
  return out ? `?${out}` : ''
}

// query is what GET /items is asked for a library with these filters.
export function query(library: number, f: Filters): ItemsQuery {
  const s = sorts.find((x) => x.value === f.sort)!
  return {
    library,
    type: f.type || undefined,
    played: f.unwatched ? false : undefined,
    genre: f.genre || undefined,
    sort: s.sort,
    order: s.order,
  }
}

export function filtered(f: Filters): boolean {
  return !!(f.type || f.unwatched || f.genre)
}

// My list's filters: one kind or all, and the order (section 1, My list).
export interface ListFilters {
  type: '' | 'movie' | 'series' | 'video'
  sort: 'listed' | 'title'
}

export const listSorts = [
  { value: 'listed', label: 'Date added, newest first' },
  { value: 'title', label: 'Title, A to Z' },
] as const

export function readList(q: URLSearchParams): ListFilters {
  const t = q.get('type')
  return {
    type: t === 'movie' || t === 'series' || t === 'video' ? t : '',
    sort: q.get('sort') === 'title' ? 'title' : 'listed',
  }
}

export function writeList(f: ListFilters): string {
  const q = new URLSearchParams()
  if (f.type) q.set('type', f.type)
  if (f.sort !== 'listed') q.set('sort', f.sort)
  const out = q.toString()
  return out ? `?${out}` : ''
}

// listQuery is what GET /items is asked for My list.
export function listQuery(f: ListFilters): ItemsQuery {
  return { list: true, type: f.type || undefined, sort: f.sort, order: f.sort === 'title' ? 'asc' : 'desc' }
}

// A home-videos library's view by folder (A3): the folder, Unwatched, and
// the order, as its address carries them.
export interface VideoFilters {
  folder: string
  unwatched: boolean
  sort: 'date' | 'date-asc' | 'title'
}

export const videoSorts = [
  { value: 'date', label: 'Date, newest first' },
  { value: 'date-asc', label: 'Date, oldest first' },
  { value: 'title', label: 'Title, A to Z' },
] as const

// folderPath tidies a folder as an address gives it: no slash at either
// end, none twice.
export function folderPath(p: string | null): string {
  return (p ?? '').split('/').filter(Boolean).join('/')
}

export function readVideos(q: URLSearchParams): VideoFilters {
  const s = q.get('sort')
  const o = q.get('order')
  return {
    folder: folderPath(q.get('folder')),
    unwatched: q.get('unwatched') === '1',
    sort: s === 'title' ? 'title' : o === 'asc' ? 'date-asc' : 'date',
  }
}

export function writeVideos(f: VideoFilters): string {
  const q = new URLSearchParams()
  if (f.folder) q.set('folder', f.folder)
  if (f.unwatched) q.set('unwatched', '1')
  if (f.sort === 'title') q.set('sort', 'title')
  if (f.sort === 'date-asc') {
    q.set('sort', 'date')
    q.set('order', 'asc')
  }
  const out = q.toString().replace(/%2F/g, '/')
  return out ? `?${out}` : ''
}

// videosQuery is what GET /items is asked for the videos directly in a
// folder (docs/04-api.md, section 4.3). The top is asked for as "/": a query
// leaves an empty value out, which would ask for the whole library, and the
// API ignores a slash at either end.
export function videosQuery(library: number, f: VideoFilters): ItemsQuery {
  return {
    library,
    folder: folderPath(f.folder) || '/',
    played: f.unwatched ? false : undefined,
    sort: f.sort === 'title' ? 'title' : 'date',
    order: f.sort === 'date-asc' || f.sort === 'title' ? 'asc' : 'desc',
  }
}

// crumbs are the folders above and including one, for the line of links
// at the top: "2019/Summer" is 2019, then 2019/Summer.
export function crumbs(folder: string): { name: string; path: string }[] {
  const parts = folderPath(folder).split('/').filter(Boolean)
  return parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join('/') }))
}
