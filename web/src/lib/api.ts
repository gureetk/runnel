// SPDX-License-Identifier: GPL-3.0-or-later
// The calls of docs/04-api.md that the web interface makes. Every call goes
// to the server that served the page, under /api/v1.

import type { Session, Task } from './admin.ts'

export const base = '/api/v1'

// ApiError is an answer that was not a success, in the API's error shape, or
// no answer at all (status 0, code "unreachable").
export class ApiError extends Error {
  status: number
  code: string
  retryAfter: number | null
  // busy is what a 503 busy says beside its error (section 7.3).
  busy?: Busy
  // reason is why a 409 unsupported is one that no other codec or size
  // would change, such as "dolby_vision" (section 7.3).
  reason?: string
  constructor(status: number, code: string, message: string, retryAfter: number | null = null, busy?: Busy, reason?: string) {
    super(message)
    this.status = status
    this.code = code
    this.retryAfter = retryAfter
    this.busy = busy
    this.reason = reason
  }
}

// Busy is why no transcode could be let in, and who holds each slot: a
// person and a device, and never what plays.
export interface Busy {
  reason?: string
  holders?: { user: string | null; device: string | null; stalled_ms: number }[]
}

export interface ServerInfo {
  product: string
  name: string
  version: string
  instance_id: string
  setup_done: boolean
  api: { version: number; revision?: number; features: string[]; min_client?: Record<string, string> }
  // transcode is what the server can re-encode to (section 3.1).
  transcode?: { video?: string[]; depth10?: string[] }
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

// Stats are what GET /admin/stats gives (section 8.7).
export interface Stats {
  version: string
  started_at: number
  memory: { rss: number }
  database: { size: number; seq: number }
  counts: { libraries: number; movies: number; series: number; episodes: number; videos: number; files: number; users: number }
  // slots is the most transcodes at once: the number set, or with
  // slots_auto the most the machine may run, which decides (D76).
  limits: { slots: number; slots_auto: boolean; warmups: number; child_memory: number }
  // full is why a transcode asked for now would be refused, or null.
  in_use: { slots: number; warmups: number; full: string | null }
  // nightly_copy is why the last nightly copy of the database was not made,
  // while none has been made since, or null.
  nightly_copy: { failed_at: number; error: string; newest_at: number | null } | null
}

// Waiting is a device waiting with a pairing code, as the code's lookup
// gives it (section 3.3).
export interface Waiting {
  code: string
  device: { name: string; client: string }
  expires_in_ms: number
}

// AdminUser is a person as an admin's list gives them (section 8.6).
export interface AdminUser {
  id: number
  name: string
  is_admin: boolean
  has_password: boolean
  devices: number
  last_active_at: number | null
  libraries: number[] | null
}

// MyDevice is one of a person's signed-in devices (section 3.5). Its scope
// is what its sign-in may do, 'full' or 'playback' (section 3.2; D62); a
// scope the page does not know is read as the smaller one.
export interface MyDevice {
  id: number
  name: string
  client: string
  scope: string
  signed_in_at: number
  last_used_at: number | null
  current: boolean
}

// AdminDevice is a signed-in device as an admin's list gives it, one for
// each person on a device (section 8.6).
export interface AdminDevice extends MyDevice {
  user: { id: number; name: string }
}

// Pairing is a device waiting with a pairing code, as an admin's list gives
// it: without the code (section 8.6).
export interface Pairing {
  device: { name: string; client: string }
  created_at: number
  expires_in_ms: number
}

// ReviewItem is a film or series to match, or an episode without a
// number, as the review list gives it (section 8.4).
export interface ReviewItem {
  id: number
  type: 'movie' | 'series' | 'episode'
  library_id: number
  library: string
  title: string
  year: number | null
  path: string
  state: 'unmatched' | 'review'
  confidence: number | null
  // stray: its folder, in a grouping folder, fits none of its rules.
  // same_as: another series of its library, which shares a provider's id.
  why: {
    reason: string
    candidates?: number
    best?: number
    second?: number
    files?: number
    episodes?: number
    stray?: boolean
    same_as?: { id: number; title: string; path: string }
  }
  series_id?: number
  series_title?: string
  season?: number | null
}

// Candidate is a match a provider offers for an item (section 8.4).
export interface Candidate {
  provider: string
  id: string
  title: string
  original_title: string | null
  year: number | null
  poster: string | null
  score: number
}

// MatchChoice is what PUT /admin/items/{id}/match takes.
export interface MatchChoice {
  provider: 'tmdb' | 'none'
  value?: string
  season_offset?: number
  episode_offset?: number
  numbering?: '' | 'seasons' | 'absolute'
}

// MatchNow is a film's or a series' match as it is, with what was given
// with it: what a dialog that changes it begins from (section 8.4).
export interface MatchNow {
  match: { state: 'unmatched' | 'matched' | 'manual' | 'review' | 'ignored'; confidence: number | null }
  title: string
  year: number | null
  poster: Image | null
  provider: 'tmdb' | 'none' | null
  value: string | null
  season_offset: number
  episode_offset: number
  numbering: 'seasons' | 'absolute' | null
  anime_lists: { season_offset: number; episode_offset: number } | null
}

// UnlistedEpisode is an episode of a matched series that TMDB does not
// list (section 8.4). left: an admin has left it as it is.
export interface UnlistedEpisode {
  id: number
  season: number
  episode: number
  episode_end: number | null
  absolute: number | null
  title: string
  path: string
  left: boolean
}

// MatchPreview is how a series' files would map (section 8.4, dry_run).
export interface MatchPreview {
  files: number
  mapped: number
  unmapped: number
  samples: { n: number; file: string; season: number | null; episode: number | null; title: string | null }[]
}

// ImportRequest is what starts an import from Jellyfin, or its dry run
// (section 8.5; docs/06-library-and-metadata.md, section 7).
export interface ImportRequest {
  url: string
  api_key: string
  users: Record<string, string>
  paths: { from: string; to: string }[]
  dry_run: boolean
}

// ImportReport is the running or the last import's state and report.
export interface ImportReport {
  state: 'running' | 'done' | 'failed'
  dry_run: boolean
  at: number
  finished_at: number | null
  version: string | null
  joined: number
  not_joined: number
  series_joined: number
  series_not_joined: number
  matches: number
  states: Record<string, number>
  added: number
  listed: Record<string, number>
  favorites_left_out: number | null
  missing: { type: string; path: string; reason: string }[]
  missing_more: number
  error: string | null
}

// Prefs are a choice of tracks: a season's own, a series', the person's
// default for a library or their general one (section 7.8; D110). The title, the channels and the forced flag are what the
// chosen tracks looked like (`track_flags`): a server without the name
// sends none of them, and a choice made of languages has them null.
export interface Prefs {
  audio_lang: string | null
  audio_title?: string | null
  audio_channels?: number | null
  sub_lang: string | null
  sub_title?: string | null
  sub_forced?: boolean | null
  sub_mode: 'off' | 'forced' | 'auto' | 'on'
}
export interface SeriesPrefs extends Prefs {
  series_id: number
  title: string
}
export interface SeasonPrefs extends Prefs {
  season_id: number
  series_id: number
  series_title: string
  season: number
  title: string
}
export interface LibraryPrefs extends Prefs {
  library_id: number
  name: string
}
// MyPrefs are the general default and every library, series and season with
// a choice of its own.
export interface MyPrefs {
  defaults: Prefs
  libraries: LibraryPrefs[]
  series: SeriesPrefs[]
  seasons: SeasonPrefs[]
}

// SignedIn is what a sign-in answers. The page signs in with a password or
// the setup code, which give a full token (section 3.2), so it keeps
// nothing of the scope.
export interface SignedIn {
  token: string
  scope?: string
  user: User
}

export interface Library {
  id: number
  name: string
  kind: 'movies' | 'shows' | 'mixed' | 'videos'
  new_on_home: boolean
  items: number
  unplayed: number
  // formats are the kinds of video the library holds, the most files
  // first (section 4.1).
  formats: { codec: string | null; bit_depth: number | null; files: number }[]
  roots: { id: number; available: boolean }[]
  seq: number
}

// HeldBuild is a scan whose changes wait for an admin: they would remove or
// merge more than a few items at once, and nothing of them was written
// (docs/04-api.md, section 8.2).
export interface HeldBuild {
  since: number
  removes: number
  folders: { root_id: number; path: string; removes: number }[]
  examples: { type: 'movie' | 'series' | 'video'; title: string; path: string; removes: number; into: string | null }[]
}

// AdminLibrary is a library as an admin sees it, with its folders and what
// a scan is doing (docs/04-api.md, section 8.2).
export interface AdminLibrary {
  id: number
  name: string
  kind: Library['kind']
  profile: 'default' | 'anime'
  new_on_home: boolean
  items: number
  scan: { state: 'idle' | 'walking' | 'probing' | 'failed'; done?: number; total?: number }
  held: HeldBuild | null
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
  new_on_home?: boolean
}

// LibraryChange is what PATCH /admin/libraries/{id} takes: any of it.
export interface LibraryChange {
  name?: string
  kind?: Library['kind']
  profile?: 'default' | 'anime'
  new_on_home?: boolean
  add_roots?: string[]
  remove_roots?: number[]
  // A folder of the library, by its id, and the path it is at now.
  move_roots?: { id: number; path: string }[]
}

// ParseReport is how a library's files' names were read (section 8.2).
export interface ParseReport {
  libraries: { id: number; name: string; kind: Library['kind']; files: number; counts: Record<string, number>; noted: number; unreadable: number }[]
  files: {
    file_id: number
    library_id: number
    path: string
    class: string
    title?: string
    year?: number | null
    season?: number | null
    episode?: number | null
    episode_end?: number | null
    note?: string
  }[]
  unreadable: { file_id: number; library_id: number; path: string; error: string }[]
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
  anime_files: { enabled: boolean; files?: AnimeFile[] }
  // The language of titles and details, and the country of age ratings,
  // such as "de-DE": the server's environment alone sets it.
  metadata_language?: string
}

// AnimeFile is one of the anime profile's two files, as GET /admin/settings
// names it (section 8.1; D54).
export interface AnimeFile {
  name: string
  url: string
  source: string
  licence: string | null
  every_days: number
  version: string | null
  entries: number
  fetched_at: number | null
  error: string | null
}

// UpdateState is what the check for a newer release found (section 8.8).
export interface UpdateState {
  check: boolean
  current: string
  newest: string | null
  newer: boolean | null
  url: string | null
  checked_at: number | null
  error: string | null
  // How the server was installed, which says how to update it (D46, D57).
  install: 'service' | 'container'
}

// PlayRow is one row of the playback log (section 8.7): a start, or what
// went wrong (play_failures).
export interface PlayRow {
  id: number
  at: number
  user: { id: number | null; name: string } | null
  device: string | null
  client: string | null
  item_id: number | null
  title: string | null
  mode: 'direct' | 'transcode' | 'sidecar' | 'remux' | string
  warmed: boolean
  server_first_byte_ms: number | null
  client_loaded_ms: number | null
  client_playing_ms: number | null
  decoder: string | null
  hardware: boolean | null
  dropped_frames: number | null
  encoder: string | null
  outcome: 'played' | 'start_failed' | 'busy' | 'fell_back' | 'died' | string
  reason: string | null
  error: string | null
  // tried are the encoders that gave no output, in the order they were
  // tried.
  tried: { decode?: string; encoder: string; error: string }[]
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
  encoders: { v: 'hevc' | 'h264' | 'vp9' | 'av1'; depth: number; how: 'hardware' | 'software'; encoder: string; works: boolean; error: string | null }[]
}

// Image is one picture of an item or a person, at the widths the server
// keeps (section 6).
export interface Image {
  key: string
  w: number[]
  ar: number
  color: string | null
}

export type ItemType = 'movie' | 'series' | 'season' | 'episode' | 'collection' | 'video'

export interface PlayState {
  position_ms: number
  played: boolean
  play_count: number
  last_played_at: number | null
  // file_id is the file a playback last saved the state from, or null.
  file_id: number | null
}

// Play is what Play on a card starts from the beginning (section 2.1).
export interface Play {
  file_id: number
  codec: string | null
  profile: string | null
  bit_depth: number | null
  hdr: string | null
  versions: number
}

// Card is the short form of an item, in every list (section 2.1). Fields
// that metadata brings are absent until it has arrived.
export interface Card {
  id: number
  type: ItemType
  library_id: number
  root_id?: number
  title: string
  sort_title: string
  overview?: string
  year?: number
  date?: string
  runtime_ms?: number
  rating?: number
  content_rating?: string
  genres?: string[]
  series_id?: number
  series_title?: string
  // season_id is an episode's season, whose episodes are GET /items?parent=.
  season_id?: number
  season?: number
  episode?: number | null
  episode_order?: number
  episode_end?: number | null
  absolute?: number | null
  folder?: string
  collection_id?: number
  available: boolean
  images?: Partial<Record<'poster' | 'backdrop' | 'thumb' | 'logo', Image>>
  state?: PlayState
  play?: Play
  counts?: { episodes?: number; unplayed?: number; seasons?: number; films?: number }
  listed_at?: number
  added_at?: number
  new_episodes?: number
  credit?: { kind: 'cast' | 'crew'; role: string; episodes?: number }
  seq: number
}

export interface Stream {
  idx: number | null
  codec: string | null
  lang: string | null
  title: string | null
  default: boolean
  forced: boolean
  // The flags a file's own track carries (`track_flags`); false is not
  // flagged. A server without the name sends none.
  comment?: boolean
  original?: boolean
  dub?: boolean
  external_id?: string | null
  in_transcode?: boolean
}

export interface MediaFile {
  id: number
  label: string | null
  part: number
  available: boolean
  container: string | null
  size: number
  duration_ms: number | null
  bit_rate: number | null
  video: {
    codec: string
    profile: string | null
    width: number
    height: number
    bit_depth: number | null
    fps: number | null
    hdr: string | null
    // What hdr sums up (section 2.2; hdr_facts): the transfer, pq or hlg,
    // the Dolby Vision profile with what its base layer is compatible with,
    // 0 for nothing, and HDR10+.
    transfer?: string | null
    dv_profile?: number | null
    dv_compat?: number | null
    hdr10plus?: boolean
    // mp4_codecs names the stream as a browser asks about it, or null when
    // it cannot be given to a page as it is (section 2.2; browser_streams).
    mp4_codecs?: string | null
  } | null
  audio: (Stream & { channels: number | null; layout: string | null; mp4_codecs?: string | null })[]
  subtitles: (Stream & { hearing_impaired: boolean })[]
  chapters?: { start_ms: number; title: string | null }[]
  // fingerprint is what the addresses of a file's fonts and tracks carry.
  fingerprint?: string | null
  attachments?: { idx: number; filename: string | null; mime: string | null; size: number }[]
}

export interface CreditEntry {
  person_id: number
  name: string
  role: string
  department?: string
  episodes?: number | null
  image?: Image
}

// Detail is everything about an item that its page needs (section 2.2),
// or a collection's detail (section 2.3).
export interface Detail extends Card {
  original_title?: string | null
  external_ids?: Record<string, string>
  match?: { state: 'unmatched' | 'matched' | 'manual' | 'review' | 'ignored'; confidence?: number | null }
  files?: MediaFile[]
  numbering?: 'seasons' | 'absolute'
  seasons?: { id: number; season: number; title: string; counts: { episodes: number; unplayed: number } }[]
  resume?: { id: number; season?: number; episode?: number | null; position_ms: number }
  credits?: { cast: CreditEntry[]; crew: CreditEntry[] }
  collection?: { id: number; title: string }
  items?: Card[]
  prev?: { id: number } | null
  next?: { id: number; title: string; season: number; episode: number | null } | null
  prefs?: Prefs
  // prefs_fallback are the levels behind prefs, in order (`prefs_levels`).
  prefs_fallback?: (Prefs & { level: string })[]
}

// Progress is one report of a playback (section 7.6).
export interface ProgressReport {
  session: string
  seq: number
  item_id: number
  file_id: number
  position_ms: number
  state: 'playing' | 'paused' | 'stopped'
  mode: 'remux' | 'transcode'
  audio_idx?: number | null
  sub_idx?: number | null
  timings?: { pressed_to_loaded_ms?: number; pressed_to_playing_ms?: number }
  stats?: { decoder?: string; dropped_frames?: number; warmed?: boolean }
}

// PrepareRequest is the body of a prepare (section 7.5).
export interface PrepareRequest {
  mode: 'direct' | 'transcode'
  start_ms?: number
  container?: 'mp4'
  extract?: boolean
  v?: string
  depth?: number
  max_h?: number
}

export interface PersonDetail {
  id: number
  name: string
  department: string | null
  titles: number
  image?: Image
}

export interface Previous {
  item_id: number
  position_ms: number
  played: boolean
  play_count: number
  last_played_at: number | null
  file_id: number | null
}

// Marked is what a mark with ?return=previous answers (section 7.7).
export interface Marked {
  previous: Previous[]
  seq: number
}

export interface HomeRows {
  continue: Card[]
  next_up: Card[]
  recent: Card[]
  list: Card[]
}

export interface PickEntry {
  item: Card
  play_item: number
  play_position_ms: number
}

export interface HomePick {
  day: string
  count: number
  pick: PickEntry | null
}

export interface ItemsPage {
  items: Card[]
  next: string | null
  total?: number
}

export interface Letters {
  total: number
  letters: { letter: string; offset: number; count: number }[]
}

export interface Genre {
  name: string
  items: number
  libraries: number[]
}

// ItemsQuery is what GET /items takes (section 4.3).
export interface ItemsQuery {
  library?: number
  type?: string
  genre?: string
  played?: boolean
  list?: boolean
  collection?: number
  person?: number
  folder?: string
  sort?: string
  order?: 'asc' | 'desc'
  limit?: number
  offset?: number
  cursor?: string
  [k: string]: string | number | boolean | undefined
}

// Hooks lets the rest of the page learn of what every call finds: whether
// the server answers, and whether a token was refused.
export const hooks = {
  reached: () => {},
  unreachable: () => {},
  refused: (_token: string) => {},
}

type Query = Record<string, string | number | boolean | undefined | null>

// The page's own version is the server's: the server serves the page. It is
// known once GET /server has answered, and until then no header is sent,
// which the server serves as before.
let pageVersion = ''

export function setPageVersion(version: string) {
  pageVersion = version
}

// clientHeader is X-Runnel-Client, "runnel-web/v0.4.0 (web)": the app and
// its version, as device.client has them at sign-in, and its platform
// (docs/04-api.md, section 1). A version the server cannot read, such as
// "dev", is never refused. An empty version gives no header.
export function clientHeader(version: string): string | null {
  return version ? `runnel-web/${version} (web)` : null
}

export async function call<T>(
  method: string,
  path: string,
  opts: { token?: string; body?: unknown; query?: Query; keepalive?: boolean } = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const client = clientHeader(pageVersion)
  if (client) headers['X-Runnel-Client'] = client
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
      keepalive: opts.keepalive,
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

// approval is what POST /auth/pair/approve takes: the code, the person when
// an admin signs the device in as someone else, and what the device may do.
export function approval(code: string, userID: number | undefined, full: boolean): { code: string; user_id?: number; scope: 'full' | 'playback' } {
  const scope = full ? 'full' : 'playback'
  return userID === undefined ? { code, scope } : { code, user_id: userID, scope }
}

// media is a GET of a stream or a file under /files/, whose answer is read
// as it comes. It sends the same headers as call, so that no token is ever in
// an address. An answer that was not a success is an ApiError.
export async function media(token: string, path: string, query: Query = {}, signal?: AbortSignal): Promise<Response> {
  const headers: Record<string, string> = {}
  const client = clientHeader(pageVersion)
  if (client) headers['X-Runnel-Client'] = client
  headers.Authorization = `Bearer ${token}`
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null && v !== '') q.set(k, String(v))
  const s = q.toString()
  let res: Response
  try {
    res = await fetch(base + path + (s ? '?' + s : ''), { headers, credentials: 'omit', signal })
  } catch (e) {
    if (signal?.aborted) throw e
    hooks.unreachable()
    throw new ApiError(0, 'unreachable', 'The server could not be reached.')
  }
  hooks.reached()
  if (!res.ok) {
    let data: unknown = null
    try {
      data = await res.json()
    } catch {
      data = null
    }
    const e = (data as { error?: { code?: string; message?: string } } | null)?.error
    const ra = Number(res.headers.get('Retry-After'))
    const busy = e?.code === 'busy' ? (data as Busy) : undefined
    const reason = e?.code === 'unsupported' ? (data as { reason?: string }).reason : undefined
    const err = new ApiError(res.status, e?.code ?? 'internal', e?.message ?? res.statusText, Number.isFinite(ra) && ra > 0 ? ra : null, busy, reason)
    if (res.status === 401 && err.code === 'unauthorized') hooks.refused(token)
    throw err
  }
  return res
}

export const api = {
  progress: (token: string, r: ProgressReport, keepalive = false) => call<void>('POST', '/progress', { token, body: r, keepalive }),
  prepare: (token: string, file: number, r: PrepareRequest) => call<{ ticket?: string } | undefined>('POST', `/files/${file}/prepare`, { token, body: r }),
  server: () => call<ServerInfo>('GET', '/server'),
  login: (name: string, password: string, device: Device) =>
    call<SignedIn>('POST', '/auth/login', { body: { name, password, device } }),
  logout: (token: string) => call<void>('POST', '/auth/logout', { token }),
  me: (token: string) => call<{ user: User & { has_password: boolean } }>('GET', '/auth/me', { token }),
  pairing: (token: string, code: string) => call<Waiting>('GET', `/auth/pair/${encodeURIComponent(code)}`, { token }),
  // approve lets the device in to browse and to watch, or with full for
  // everything its person may do; the scope is always said (section 3.3).
  approve: (token: string, code: string, userID?: number, full = false) =>
    call<void>('POST', '/auth/pair/approve', { token, body: approval(code, userID, full) }),
  stats: (token: string) => call<Stats>('GET', '/admin/stats', { token }),
  serverLog: (token: string) => call<{ lines: string[] }>('GET', '/admin/log', { token }),
  sessions: (token: string) => call<{ sessions: Session[] }>('GET', '/admin/sessions', { token }),
  stopSession: (token: string, id: string) => call<void>('DELETE', `/admin/sessions/${encodeURIComponent(id)}`, { token }),
  tasks: (token: string) => call<{ work: Task[] }>('GET', '/admin/tasks', { token }),
  cancelTasks: (token: string, kind: string, library: number | null) =>
    call<{ count: number }>('POST', '/admin/tasks/cancel', { token, body: { kind, library_id: library } }),
  retryTasks: (token: string, kind: string, library: number | null) =>
    call<{ count: number }>('POST', '/admin/tasks/retry', { token, body: { kind, library_id: library } }),
  // allowRemoves lets a held build of the library through, as far as the
  // number of items the admin read that it would remove or merge.
  scan: (token: string, library?: number, allowRemoves?: number) =>
    call<object>('POST', '/admin/scan', {
      token,
      body: library === undefined ? {} : allowRemoves === undefined ? { library_id: library } : { library_id: library, allow_removes: allowRemoves },
    }),
  users: (token: string) => call<{ users: AdminUser[] }>('GET', '/admin/users', { token }),
  addUser: (token: string, u: { name: string; password?: string; is_admin: boolean; libraries?: number[] | null }) =>
    call<{ id: number }>('POST', '/admin/users', { token, body: u }),
  changeUser: (token: string, id: number, c: { name?: string; password?: string | null; is_admin?: boolean; libraries?: number[] | null }) =>
    call<AdminUser>('PATCH', `/admin/users/${id}`, { token, body: c }),
  removeUser: (token: string, id: number) => call<void>('DELETE', `/admin/users/${id}`, { token }),
  tokens: (token: string) => call<{ devices: AdminDevice[] }>('GET', '/admin/tokens', { token }),
  signOutToken: (token: string, id: number) => call<void>('DELETE', `/admin/tokens/${id}`, { token }),
  pairings: (token: string) => call<{ pairings: Pairing[] }>('GET', '/admin/pairings', { token }),
  review: (token: string, state?: string, cursor?: string, limit = 200) =>
    call<{ items: ReviewItem[]; counts: { unmatched: number; review: number }; next: string | null }>('GET', '/admin/review', {
      token,
      query: { state, cursor, limit },
    }),
  // An empty year asks without one, which call() would leave out of the
  // query: it is written into the address itself.
  candidates: (token: string, id: number, q?: string, year?: string) =>
    call<{ query: string; year: number | null; candidates: Candidate[] }>(
      'GET',
      `/admin/items/${id}/candidates${year === '' ? '?year=' : ''}`,
      { token, query: { q, year: year || undefined } },
    ),
  matchNow: (token: string, id: number) => call<MatchNow>('GET', `/admin/items/${id}/match`, { token }),
  // changed is false when the item had that match already.
  match: (token: string, id: number, m: MatchChoice) => call<{ changed?: boolean }>('PUT', `/admin/items/${id}/match`, { token, body: m }),
  previewMatch: (token: string, id: number, m: MatchChoice) => call<MatchPreview>('PUT', `/admin/items/${id}/match?dry_run=true`, { token, body: m }),
  forgetMatch: (token: string, id: number) => call<void>('DELETE', `/admin/items/${id}/match`, { token }),
  unlisted: (token: string, id: number) => call<{ episodes: UnlistedEpisode[] }>('GET', `/admin/items/${id}/unlisted`, { token }),
  // The answer is the ids that it changed.
  leaveUnlisted: (token: string, id: number, left: boolean, episodes: number[]) =>
    call<{ episodes: number[] }>('PUT', `/admin/items/${id}/unlisted`, { token, body: { left, episodes } }),
  jellyfinUsers: (token: string, url: string, key: string) =>
    call<{ version: string; users: { id: string; name: string }[] }>('POST', '/admin/import/jellyfin/users', { token, body: { url, api_key: key } }),
  startImport: (token: string, r: ImportRequest) => call<object>('POST', '/admin/import/jellyfin', { token, body: r }),
  importReport: (token: string, full = false) => call<ImportReport>('GET', '/admin/import/jellyfin', { token, query: { full: full || undefined } }),
  myDevices: (token: string) => call<{ devices: MyDevice[] }>('GET', '/auth/me/devices', { token }),
  signOutDevice: (token: string, id: number) => call<void>('DELETE', `/auth/me/devices/${id}`, { token }),
  // changePassword signs the person's other devices out when asked to; this
  // browser stays signed in (section 3.5).
  changePassword: (token: string, current: string, next: string, signOutOthers: boolean) =>
    call<void>('PUT', '/auth/me/password', { token, body: { current, new: next, sign_out_others: signOutOthers } }),
  prefs: (token: string) => call<MyPrefs>('GET', '/auth/me/prefs', { token }),
  setPrefs: (token: string, p: Prefs) => call<void>('PUT', '/auth/me/prefs', { token, body: p }),
  // setItemPrefs saves a choice for a series, which forgets its seasons', or
  // for a season, which is the series' choice too (section 7.8).
  setItemPrefs: (token: string, id: number, p: Prefs) => call<void>('PUT', `/items/${id}/prefs`, { token, body: p }),
  // putSeasonPrefs puts back a season's choice and leaves the series'.
  putSeasonPrefs: (token: string, id: number, p: Prefs) => call<void>('PUT', `/items/${id}/prefs`, { token, body: p, query: { season_only: true } }),
  resetItemPrefs: (token: string, id: number) => call<void>('DELETE', `/items/${id}/prefs`, { token }),
  setLibraryPrefs: (token: string, id: number, p: Prefs) => call<void>('PUT', `/libraries/${id}/prefs`, { token, body: p }),
  resetLibraryPrefs: (token: string, id: number) => call<void>('DELETE', `/libraries/${id}/prefs`, { token }),
  libraries: (token: string) => call<{ libraries: Library[] }>('GET', '/libraries', { token }),
  setup: (code: string, name: string, password: string, device: Device) =>
    call<SignedIn>('POST', '/setup', { body: { code, name, password, device } }),
  adminLibraries: (token: string) => call<{ libraries: AdminLibrary[] }>('GET', '/admin/libraries', { token }),
  addLibrary: (token: string, l: NewLibrary) => call<AdminLibrary>('POST', '/admin/libraries', { token, body: l }),
  changeLibrary: (token: string, id: number, c: LibraryChange) => call<AdminLibrary>('PATCH', `/admin/libraries/${id}`, { token, body: c }),
  removeLibrary: (token: string, id: number) => call<void>('DELETE', `/admin/libraries/${id}`, { token }),
  refreshLibrary: (token: string, id: number) => call<object>('POST', `/admin/libraries/${id}/refresh`, { token }),
  parseReport: (token: string, library: number, show: { class?: string; noted?: boolean }) =>
    call<ParseReport>('GET', '/admin/parse-report', { token, query: { library: String(library), class: show.class, noted: show.noted || undefined } }),
  folders: (token: string, path?: string) => call<Folders>('GET', '/admin/fs', { token, query: { path } }),
  settings: (token: string) => call<Settings>('GET', '/admin/settings', { token }),
  changeSettings: (token: string, change: SettingsChange) => call<Settings>('PATCH', '/admin/settings', { token, body: change }),
  encoders: (token: string) => call<Encoders>('GET', '/admin/encoders', { token }),
  checkEncoders: (token: string) => call<Encoders>('POST', '/admin/encoders/check', { token }),
  update: (token: string) => call<UpdateState>('GET', '/admin/update', { token }),
  playlog: (token: string, cursor?: string, limit = 100) =>
    call<{ rows: PlayRow[]; next: string | null }>('GET', '/admin/playlog', { token, query: { limit, cursor } }),
  home: (token: string, q: { limit?: number; library?: number } = {}) => call<HomeRows>('GET', '/home', { token, query: q }),
  homePick: (token: string, skip?: number) => call<HomePick>('GET', '/home/pick', { token, query: skip ? { skip } : undefined }),
  items: (token: string, q: ItemsQuery) => call<ItemsPage>('GET', '/items', { token, query: q }),
  letters: (token: string, q: ItemsQuery) => call<Letters>('GET', '/items/letters', { token, query: q }),
  search: (token: string, q: string, limit = 60) => call<{ items: Card[] }>('GET', '/search', { token, query: { q, limit } }),
  genres: (token: string, library?: number) => call<{ genres: Genre[] }>('GET', '/genres', { token, query: { library } }),
  // videoFolders are the folders in one folder of a home-videos library
  // (section 4.3, Folders).
  videoFolders: (token: string, library: number, folder: string) =>
    call<{ folder: string; videos: number; folders: { name: string; path: string; videos: number }[] }>('GET', '/items/folders', {
      token,
      query: { library, folder },
    }),
  item: (token: string, id: number) => call<Detail>('GET', `/items/${id}`, { token }),
  person: (token: string, id: number) => call<PersonDetail>('GET', `/people/${id}`, { token }),
  // played marks one item, or with ids several, and says what it replaced
  // and the sequence value of the mark, which Undo gives back (section 7.7).
  // A DELETE has no body, so several are marked either way by one PUT.
  played: (token: string, id: number, on: boolean) =>
    call<Marked>(on ? 'PUT' : 'DELETE', `/items/${id}/played`, { token, query: { return: 'previous' } }),
  playedMany: (token: string, ids: number[], on: boolean) =>
    call<Marked>('PUT', '/items/played', { token, body: { ids, played: on }, query: { return: 'previous' } }),
  // restore puts states back, but not those of items whose state was
  // written after the sequence value of the mark: it says which it left.
  restore: (token: string, states: Previous[], ifSeq: number) =>
    call<{ skipped: number[] }>('PUT', '/items/state', { token, body: { if_seq: ifSeq, states } }),
  list: (token: string, id: number, on: boolean) => call<void>(on ? 'PUT' : 'DELETE', `/items/${id}/list`, { token }),
}

// img is the address of a picture at a width the server keeps: the
// narrowest at or above the one asked for, or else the widest.
export function img(i: Pick<Image, 'key' | 'w'>, w: number): string {
  const ws = [...i.w].sort((a, b) => a - b)
  const pick = ws.find((x) => x >= w) ?? ws[ws.length - 1] ?? w
  return `${base}/img/${i.key}/${pick}`
}

// srcset lists every width the server keeps, for the browser to choose.
export function srcset(i: Pick<Image, 'key' | 'w'>): string {
  return [...i.w].sort((a, b) => a - b).map((w) => `${base}/img/${i.key}/${w} ${w}w`).join(', ')
}
