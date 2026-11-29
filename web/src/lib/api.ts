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

async function call<T>(method: string, path: string, opts: { token?: string; body?: unknown } = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (opts.token) headers.Authorization = `Bearer ${opts.token}`
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  let res: Response
  try {
    res = await fetch(base + path, {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      credentials: 'omit',
    })
  } catch {
    throw new ApiError(0, 'unreachable', 'The server could not be reached.')
  }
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
    throw new ApiError(res.status, e?.code ?? 'internal', e?.message ?? res.statusText, Number.isFinite(ra) && ra > 0 ? ra : null)
  }
  return data as T
}

export const api = {
  server: () => call<ServerInfo>('GET', '/server'),
  login: (name: string, password: string, device: Device) =>
    call<SignedIn>('POST', '/auth/login', { body: { name, password, device } }),
  logout: (token: string) => call<void>('POST', '/auth/logout', { token }),
}
