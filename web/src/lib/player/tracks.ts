// SPDX-License-Identifier: GPL-3.0-or-later
// Fetching a file's subtitle tracks and its fonts (docs/04-api.md, section
// 7.9). Both are kept by the browser for as long as the file is the same,
// their addresses carrying its fingerprint.
import { ApiError, media } from '../api.ts'
import type { MediaFile } from '../api.ts'
import { subKind, type SubTrack } from './pick.ts'

// patient asks again while the server says the pass over the file has to
// wait, as Retry-After says, a few times.
async function patient(ask: () => Promise<Response>, signal: AbortSignal): Promise<Response> {
  for (let tries = 0; ; tries++) {
    try {
      return await ask()
    } catch (e) {
      if (!(e instanceof ApiError && e.code === 'busy') || tries >= 4) throw e
      await new Promise((r) => setTimeout(r, (e.retryAfter ?? 5) * 1000))
      signal.throwIfAborted()
    }
  }
}

// trackText is a text track as an ASS file.
export async function trackText(token: string, file: MediaFile, track: SubTrack, signal: AbortSignal): Promise<string> {
  const res = await patient(
    () =>
      track.idx !== null
        ? media(token, `/files/${file.id}/subs/${track.idx}.ass`, { fp: file.fingerprint }, signal)
        : media(token, `/files/${file.id}/external/${track.external_id}.ass`, {}, signal),
    signal,
  )
  return res.text()
}

export const isFont = (a: { filename: string | null; mime: string | null }) => /font|truetype|opentype/i.test(a.mime ?? '') || /\.(ttf|otf|ttc|woff2?)$/i.test(a.filename ?? '')

// fileFonts are the fonts attached to a file. One that cannot be fetched is
// left out: its lines are drawn in another.
export async function fileFonts(token: string, file: MediaFile, signal: AbortSignal): Promise<Uint8Array[]> {
  const fonts = (file.attachments ?? []).filter(isFont)
  const all = await Promise.all(
    fonts.map(async (a) => {
      try {
        const res = await patient(() => media(token, `/files/${file.id}/attachments/${a.idx}`, { fp: file.fingerprint }, signal), signal)
        return new Uint8Array(await res.arrayBuffer())
      } catch {
        return null
      }
    }),
  )
  return all.filter((f): f is Uint8Array<ArrayBuffer> => f !== null)
}

// fetchAhead gets a styled track's fonts before Play is pressed, so that
// they are there when the picture is (rule 13). The browser keeps them.
export function fetchAhead(token: string, file: MediaFile, track: SubTrack | null, signal: AbortSignal) {
  if (track && subKind(track) === 'styled') void fileFonts(token, file, signal).catch(() => {})
}
