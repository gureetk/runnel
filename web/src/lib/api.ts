// SPDX-License-Identifier: GPL-3.0-or-later
// The calls of docs/04-api.md that the web interface makes. Every call goes
// to the server that served the page, under /api/v1.

export const base = '/api/v1'

// ApiError is an answer that was not a success, in the API's error shape, or
// no answer at all (status 0, code "unreachable").
export class ApiError extends Error {
  status: number
  code: string
  retryAfter: number | null
  constructor(status: number, code: string, message: string, retryAfter: number | null = null) {
    super(message)
    this.status = status
    this.code = code
    this.retryAfter = retryAfter
  }
}

export interface ServerInfo {
  product: string
  name: string
  version: string
  instance_id: string
  setup_done: boolean
  api: { version: number; features: string[] }
}

export interface User {
  id: number
  name: string
  is_admin: boolean
}

export interface Device {
  id: string
  name: string
  client: string
}

export interface SignedIn {
  token: string
  user: User
}

export interface Library {
  id: number
  name: string
  kind: 'movies' | 'shows' | 'mixed' | 'videos'
  items: number
  unplayed: number
  roots: { id: number; available: boolean }[]
  seq: number
}

// AdminLibrary is a library as an admin sees it, with its folders and what
// a scan is doing (docs/04-api.md, section 8.2).
export interface AdminLibrary {
  id: number
  name: string
  kind: Library['kind']
  profile: 'default' | 'anime'
  items: number
  scan: { state: 'idle' | 'walking' | 'probing' | 'failed'; done?: number; total?: number }
  roots: {
    id: number
    path: string
    available: boolean
    last_scan: { at: number; ms: number; added: number; changed: number; removed: number; error: string | null } | null
  }[]
}

export interface NewLibrary {
  name: string
  kind: Library['kind']
  profile: 'default' | 'anime'
  roots: string[]
}

// Folders are the folders inside one on the server (section 8.2).
export interface Folders {
  path: string
  parent: string | null
  truncated: boolean
  folders: { name: string; path: string; entries: number | null; readable: boolean }[]
}

// Settings are what an admin can change while the server runs (section 8.1).
export interface Settings {
  server_name: { value: string | null; locked: boolean }
  tmdb_key: { set: boolean; hint: string | null; ok: boolean | null; checked_at: number | null; locked: boolean }
  anime_files: { enabled: boolean }
}

export interface SettingsChange {
  server_name?: string | null
  tmdb_key?: string | null
  anime_files?: boolean
}

// Encoders are what the server found it can encode (section 8.7).
export interface Encoders {
  checked_at: number
  hw: string
  encoders: { v: 'hevc' | 'h264'; depth: number; how: 'hardware' | 'software'; encoder: string; works: boolean; error: string | null }[]
}

// Hooks lets the rest of the page learn of what every call finds: whether
// the server answers, and whether a token was refused.
export const hooks = {
  reached: () => {},
  unreachable: () => {},
  refused: (_token: string) => {},
}

type Query = Record<string, string | number | boolean | undefined | null>

export async function call<T>(
  method: string,
  path: string,
  opts: { token?: string; body?: unknown; query?: Query } = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (opts.token) headers.Authorization = `Bearer ${opts.token}`
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  let url = base + path
  if (opts.query) {
    const q = new URLSearchParams()
    for (const [k, v] of Object.entries(opts.query)) if (v !== undefined && v !== null && v !== '') q.set(k, String(v))
    const s = q.toString()
    if (s) url += (url.includes('?') ? '&' : '?') + s
  }
  let res: Response
  try {
    res = await fetch(url, {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      credentials: 'omit',
    })
  } catch {
    hooks.unreachable()
    throw new ApiError(0, 'unreachable', 'The server could not be reached.')
  }
  hooks.reached()
  if (res.status === 204) return undefined as T
  let data: unknown = null
  try {
    data = await res.json()
  } catch {
    data = null
  }
  if (!res.ok) {
    const e = (data as { error?: { code?: string; message?: string } } | null)?.error
    const ra = Number(res.headers.get('Retry-After'))
    const err = new ApiError(res.status, e?.code ?? 'internal', e?.message ?? res.statusText, Number.isFinite(ra) && ra > 0 ? ra : null)
    if (res.status === 401 && opts.token && err.code === 'unauthorized') hooks.refused(opts.token)
    throw err
  }
  return data as T
}

export const api = {
  server: () => call<ServerInfo>('GET', '/server'),
  login: (name: string, password: string, device: Device) =>
    call<SignedIn>('POST', '/auth/login', { body: { name, password, device } }),
  logout: (token: string) => call<void>('POST', '/auth/logout', { token }),
  me: (token: string) => call<{ user: User & { has_password: boolean } }>('GET', '/auth/me', { token }),
  libraries: (token: string) => call<{ libraries: Library[] }>('GET', '/libraries', { token }),
  setup: (code: string, name: string, password: string, device: Device) =>
    call<SignedIn>('POST', '/setup', { body: { code, name, password, device } }),
  adminLibraries: (token: string) => call<{ libraries: AdminLibrary[] }>('GET', '/admin/libraries', { token }),
  addLibrary: (token: string, l: NewLibrary) => call<AdminLibrary>('POST', '/admin/libraries', { token, body: l }),
  folders: (token: string, path?: string) => call<Folders>('GET', '/admin/fs', { token, query: { path } }),
  settings: (token: string) => call<Settings>('GET', '/admin/settings', { token }),
  changeSettings: (token: string, change: SettingsChange) => call<Settings>('PATCH', '/admin/settings', { token, body: change }),
  encoders: (token: string) => call<Encoders>('GET', '/admin/encoders', { token }),
  checkEncoders: (token: string) => call<Encoders>('POST', '/admin/encoders/check', { token }),
}
