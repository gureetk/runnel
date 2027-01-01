// SPDX-License-Identifier: GPL-3.0-or-later
// The words of Libraries and How names were read (docs/18-web-interface.md,
// section 5): a library's count, its last scan and state as an admin reads
// them, and how a file's name was read. Pure, so that it is tested without
// a browser.
import type { AdminLibrary, HeldBuild, Library, ParseReport } from './api.ts'
import { ago, n } from './admin.ts'

export const kindNames: Record<Library['kind'], string> = { movies: 'Films', shows: 'Shows', mixed: 'Films and shows', videos: 'Home videos' }

// kindName names a library's kind. A newer server may have kinds this page
// does not know, and they read as a library like any other (D61).
export const kindName = (kind: Library['kind']): string => kindNames[kind] ?? 'Library'

// nextFolder is the first folder that can be chosen from index i on, going
// down (1) or up (-1), or -1 for none: the arrows of the folder browser pass
// over the folders the server cannot read.
export function nextFolder(folders: readonly { readable: boolean }[], i: number, step: 1 | -1): number {
  for (; i >= 0 && i < folders.length; i += step) if (folders[i].readable) return i
  return -1
}

type Profile = AdminLibrary['profile']

// canBeAnime is whether a library of that kind can have the anime profile
// (docs/04-api.md, section 8.2): every kind that is looked up, films too,
// whose films are then looked for among the anime files' film entries
// (docs/06-library-and-metadata.md, section 6.5). A home-videos library
// matches nothing, so the server takes the default profile only.
export const canBeAnime = (kind: Library['kind']): boolean => kind !== 'videos'

// profileOf is the profile a library of that kind has when its switch says
// anime: the switch counts only where the kind can have the profile.
export const profileOf = (kind: Library['kind'], anime: boolean): Profile => (anime && canBeAnime(kind) ? 'anime' : 'default')

// profileChange is the profile that saving a library's changes sends, or
// undefined for none. A library that was made sends its profile. One that
// is edited sends it only when the switch moved it from what the library
// has, so that saving a new name, a folder or a kind never writes the
// profile, and so never resets it.
export const profileChange = (was: Profile | undefined, kind: Library['kind'], anime: boolean): Profile | undefined => {
  const now = profileOf(kind, anime)
  return now === was ? undefined : now
}

// animeLine is what the anime switch says it does, for a kind of library:
// the folder, or for films the film, is matched through the anime lists
// first, then by TMDB, or by TMDB alone while the lists are off.
export function animeLine(kind: Library['kind'], animeFiles: boolean, noticeShown = false): string {
  const each = kind === 'movies' ? 'film' : 'folder'
  if (animeFiles) return `Each ${each} is matched through the anime lists first, then by TMDB.`
  return noticeShown
    ? `The anime lists are off: until they are turned on below, each ${each} is matched by TMDB alone.`
    : `The anime lists are off: until an admin turns them on in About, each ${each} is matched by TMDB alone.`
}

// What a library's items are called, one and many.
const itemWords: Record<Library['kind'], [string, string]> = {
  movies: ['film', 'films'],
  shows: ['series', 'series'],
  mixed: ['film or series', 'films and series'],
  videos: ['video', 'videos'],
}

// items is "1,284 films", "1 series", "41 films and series".
export function items(l: Pick<AdminLibrary, 'kind' | 'items'>): string {
  const [one, many] = itemWords[l.kind] ?? ['item', 'items']
  return `${n(l.items)} ${l.items === 1 ? one : many}`
}

// lastScan is when the library's folders were last scanned and what that
// found, in files: the latest of its folders' scans.
export function lastScan(l: Pick<AdminLibrary, 'roots'>, now: number = Date.now()): { when: string; found: string; error: boolean } {
  const scans = l.roots.map((r) => r.last_scan).filter((s) => s !== null)
  if (!scans.length) return { when: 'Not yet', found: '', error: false }
  const at = Math.max(...scans.map((s) => s.at))
  const failed = scans.find((s) => s.error)
  if (failed) return { when: cap(ago(at, now)), found: failed.error ?? '', error: true }
  const sum = (k: 'added' | 'changed' | 'removed') => scans.filter((s) => s.at === at).reduce((a, s) => a + s[k], 0)
  const parts = [
    [sum('added'), 'added'],
    [sum('changed'), 'changed'],
    [sum('removed'), 'removed'],
  ]
    .filter(([c]) => c)
    .map(([c, w]) => `${n(c as number)} ${c === 1 ? 'file' : 'files'} ${w}`)
  return { when: cap(ago(at, now)), found: parts.length ? parts.join(', ') : 'No changes', error: false }
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

// state is the library's pill: a scan in progress first, then a scan
// whose changes are held, then a folder that is away, then a scan that
// failed.
export function state(l: Pick<AdminLibrary, 'scan' | 'roots'> & { held?: HeldBuild | null }): { label: string; tone: 'busy' | 'warn' | 'error' | 'plain' } {
  const s = l.scan
  if (s.state === 'walking') return { label: 'Scanning', tone: 'busy' }
  if (s.state === 'probing') return { label: s.total ? `Scanning ${Math.floor(((s.done ?? 0) * 100) / s.total)}%` : 'Scanning', tone: 'busy' }
  if (l.held) return { label: 'Held', tone: 'warn' }
  if (l.roots.some((r) => !r.available)) return { label: l.roots.length > 1 ? 'A folder away' : 'Folder away', tone: 'warn' }
  if (s.state === 'failed') return { label: 'Failed', tone: 'error' }
  return { label: 'Idle', tone: 'plain' }
}

// A scan whose changes are held (docs/18-web-interface.md, section 5): it
// would remove or merge more than a few items at once, so the server
// changed nothing in the folders they are in, and waits for an admin. The
// library's other folders are scanned and built as ever.

const itemsOf = (c: number) => `${n(c)} ${c === 1 ? 'item' : 'items'}`

// heldLine is the banner's sentence for a library.
export function heldLine(l: Pick<AdminLibrary, 'name'> & { held: HeldBuild }): string {
  return `A scan of ${l.name} would remove or merge ${itemsOf(l.held.removes)} at once. The folders they are in are left as they were.`
}

// heldSince is when the scan was first held: "Held 2 hours ago".
export function heldSince(h: Pick<HeldBuild, 'since'>, now: number = Date.now()): string {
  return `Held ${ago(h.since, now)}`
}

// heldFolder is a folder's line: its path and how many items would go.
export function heldFolder(f: HeldBuild['folders'][number]): string {
  return `${f.path}: ${itemsOf(f.removes)}`
}

// heldExample says what would happen to one title: it becomes part of
// another, or it is removed, with a series' episodes counted.
export function heldExample(x: HeldBuild['examples'][number]): { title: string; fate: string } {
  const episodes = x.type === 'series' && x.removes > 1 ? `, with ${n(x.removes - 1)} ${x.removes === 2 ? 'episode' : 'episodes'}` : ''
  return { title: `${x.title}${episodes}`, fate: x.into ? `would become part of ${x.into}` : 'would be removed' }
}

// letThrough is what the confirming snackbar says.
export function letThrough(l: Pick<AdminLibrary, 'name'>): string {
  return `${l.name} is being scanned again, and its changes let through`
}

// heldChanged is what the snackbar says when the server refuses to let a
// held scan through, because what is held is no longer what was shown
// (docs/04-api.md, section 8.2).
export const heldChanged = 'What the scan would change is not what was shown any more. Look at it again.'


// removingFolder says what taking a folder out of a library does, where
// it is taken out: at once, and not as what a scan finds missing, which
// is kept for 30 days; and what to do when the folder only moved.
export const removingFolder =
  "Removing a folder removes what was built from it at once, with everyone's progress in it. It is not kept for 30 days, as what a scan finds missing is. The files stay on disk. A folder that is only at another path now is moved, not removed: nothing is lost then."

// emptiedFolder says, beside it, what happens to a folder whose files
// were all moved into another folder, as when a disk is retired: what was
// built from it follows them, where a scan has found them
// (docs/06-library-and-metadata.md, section 2.1, "A folder taken out").
export const emptiedFolder =
  "If its files were moved into another folder that Runnel scans, scan that library before you remove this one. What was built from it then follows its files, with everyone's progress. What no scan has found somewhere else is removed."

// addedToo says, where folders are added and removed in one go, that the
// new ones are scanned only once that is saved, so nothing can follow its
// files into them.
export const addedToo =
  "The folders added here are scanned only after saving. If the files of the removed folder are in one of them, save the new folder first, and remove the old one once its scan is done."

// movingFolder says what giving a folder another path does.
export const movingFolder =
  "A folder at a new path keeps what was built from it, with everyone's progress. Move the folder itself first; saving scans the library there."

// movedLine is a folder's line once it was given another path.
export function movedLine(r: { path: string; to: string }): string {
  return `${r.to} · was ${r.path}`
}

// removing says what removing a library takes with it.
export function removing(l: Pick<AdminLibrary, 'kind' | 'items'>): string {
  if (!l.items) return 'It holds nothing yet. The files stay on disk.'
  return `Its ${items(l)} and everyone's progress in them are removed from Runnel. The files stay on disk.`
}

// The classes of the parse report (docs/06-library-and-metadata.md,
// section 4), as a person reads them, in the report's order.
export const classes = [
  { key: 'explicit', name: 'Plain', line: 'A season and an episode, or a year, in the name' },
  { key: 'anchored', name: 'After the title', line: "The number after the series' title, or the folder's own numbering" },
  { key: 'dash', name: 'After a dash', line: 'The number after a dash' },
  { key: 'guess', name: 'Guessed', line: 'A number that stands alone, or a film without a year' },
  { key: 'unnumbered', name: 'No number', line: 'An episode without a number' },
  { key: 'none', name: 'No title', line: 'Nothing left to name it by: it makes no item' },
] as const

export const className = (key: string): string => classes.find((c) => c.key === key)?.name ?? key

// The pill of a class: what needs a look is warn, a name that made no item
// is error.
export function classTone(key: string): 'ok' | 'warn' | 'error' | 'plain' {
  if (key === 'none') return 'error'
  if (key === 'guess' || key === 'unnumbered') return 'warn'
  return 'plain'
}

const two = (x: number) => String(x).padStart(2, '0')

// readAs is what a file's name was read as: "Salt Road (2010) S01E07",
// "Salt Road (2010) S01, no episode number", "No item".
export function readAs(f: ParseReport['files'][number]): string {
  if (f.class === 'none') return 'No item'
  let s = f.title ?? ''
  if (f.year) s += ` (${f.year})`
  if (f.class === 'unnumbered' && f.season != null) return `${s} S${two(f.season)}, no episode number`
  if (f.season != null && f.episode != null) {
    s += ` S${two(f.season)}E${two(f.episode)}`
    if (f.episode_end != null) s += `-E${two(f.episode_end)}`
  }
  return s
}

// The choices of what the names page lists, by the address's `show`:
// what needs a look (the report's own default), the noted files, every
// file, or one class.
export function showQuery(show: string): { class?: string; noted?: boolean } {
  if (show === 'noted') return { noted: true }
  if (show === 'all' || classes.some((c) => c.key === show)) return { class: show }
  return {}
}
