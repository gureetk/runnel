// SPDX-License-Identifier: GPL-3.0-or-later
// How the web interface says things: counts with separators, a library's
// kind and what it holds (docs/18-web-interface.md).
import { films, folder, library as libraryShape, shows, type Shape } from './icons.ts'
import type { Library } from './api.ts'

const nf = new Intl.NumberFormat('en')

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
