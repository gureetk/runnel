// SPDX-License-Identifier: GPL-3.0-or-later
// Addresses: which page an address names (docs/18-web-interface.md, section 1).
// Pure, so that it is tested without a browser.

// The first run's steps, by the part of their address after /setup.
export const setupSteps = ['', 'library', 'key', 'encoding', 'done'] as const
export type SetupStep = (typeof setupSteps)[number]

import { settingsPages, type SettingsPage } from './settings.ts'

// Home's rows that open in full from their "See all".
export const homeRows = ['continue', 'next-up', 'recent'] as const
export type HomeRowName = (typeof homeRows)[number]

export type Route =
  | { page: 'home' }
  | { page: 'sign-in' }
  | { page: 'who' }
  | { page: 'setup'; step: SetupStep }
  | { page: 'libraries' }
  | { page: 'library'; id: number }
  | { page: 'home-row'; row: HomeRowName }
  | { page: 'search' }
  | { page: 'genre'; name: string }
  | { page: 'item'; id: number }
  | { page: 'play'; id: number }
  | { page: 'person'; id: number }
  | { page: 'my-list' }
  | { page: 'settings'; section: SettingsPage | '' }
  | { page: 'pair' }
  | { page: 'server'; section: string; rest: string[] }
  | { page: 'not-found' }

function id(s: string | undefined): number | null {
  return s && /^[1-9][0-9]{0,15}$/.test(s) ? Number(s) : null
}

export function route(path: string): Route {
  const parts = path.split('/').filter(Boolean).map((p) => {
    try {
      return decodeURIComponent(p)
    } catch {
      return p
    }
  })
  const [a, b, ...rest] = parts
  switch (a) {
    case undefined:
      return { page: 'home' }
    case 'sign-in':
      return b === undefined ? { page: 'sign-in' } : { page: 'not-found' }
    case 'who':
      return b === undefined ? { page: 'who' } : { page: 'not-found' }
    case 'setup': {
      const step = setupSteps.find((x) => x === (b ?? ''))
      return step !== undefined && !rest.length ? { page: 'setup', step } : { page: 'not-found' }
    }
    case 'libraries':
      return b === undefined ? { page: 'libraries' } : { page: 'not-found' }
    case 'library': {
      const n = id(b)
      return n !== null && !rest.length ? { page: 'library', id: n } : { page: 'not-found' }
    }
    case 'home': {
      const row = homeRows.find((x) => x === b)
      return row && !rest.length ? { page: 'home-row', row } : { page: 'not-found' }
    }
    case 'search':
      return b === undefined ? { page: 'search' } : { page: 'not-found' }
    case 'genre':
      return b && !rest.length ? { page: 'genre', name: b } : { page: 'not-found' }
    case 'item':
    case 'person':
    case 'play': {
      const n = id(b)
      return n !== null && !rest.length ? { page: a, id: n } : { page: 'not-found' }
    }
    case 'my-list':
      return b === undefined ? { page: 'my-list' } : { page: 'not-found' }
    case 'settings': {
      const section = b === undefined ? '' : settingsPages.find((x) => x === b)
      return section !== undefined && !rest.length ? { page: 'settings', section } : { page: 'not-found' }
    }
    case 'pair':
      return b === undefined ? { page: 'pair' } : { page: 'not-found' }
    case 'server':
      return { page: 'server', section: b ?? '', rest }
  }
  return { page: 'not-found' }
}

// internal says whether a link's address is one of the page's own, so that
// following it changes the page without loading it again.
export function internal(url: URL, origin: string): boolean {
  if (url.origin !== origin) return false
  const p = url.pathname
  return !(p === '/api' || p.startsWith('/api/') || p === '/img' || p.startsWith('/img/') || p.startsWith('/assets/') || p === '/healthz' || /\.[a-z0-9]+$/i.test(p))
}

// after is the address to go on to after a sign-in or a choice of person:
// next when it is one of this server's own paths, else Home. A browser drops
// tabs and line ends from an address, and reads a backslash as a slash, so
// none of them makes one that leads to another host.
export function after(next: string | null): string {
  const at = (next ?? '').replace(/[\t\n\r]/g, '')
  return /^\/(?![/\\])/.test(at) ? at : '/'
}
