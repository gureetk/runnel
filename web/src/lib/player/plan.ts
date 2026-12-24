// SPDX-License-Identifier: GPL-3.0-or-later
// How a browser is sent a file (docs/04-api.md, section 7.9): the video as
// it is where the browser says it can decode it, and else re-encoded; the
// chosen audio track as it is, or as AAC. Pure, so that it is tested
// without a browser.
import type { MediaFile } from '../api.ts'

// Can is what MediaSource.isTypeSupported, or ManagedMediaSource's, says of
// a type such as 'video/mp4; codecs="avc1.640028"'.
export type Can = (type: string) => boolean

export interface VideoPlan {
  v: 'copy' | 'h264' | 'vp9' | 'av1' | 'hevc'
  depth?: 8
  max_h?: number
}

export const type = (media: 'video' | 'audio', codecs: string) => `${media}/mp4; codecs="${codecs}"`

// A browser is asked about Opus by both its names.
const spellings = (codecs: string) => (codecs === 'opus' ? ['opus', 'Opus'] : [codecs])

export function decodes(can: Can, media: 'video' | 'audio', codecs: string | null | undefined): boolean {
  return !!codecs && spellings(codecs).some((c) => can(type(media, c)))
}

// The codecs a re-encode is asked in, H.264 first where nothing better is
// known (rule 16), with what a browser is asked about at 8 and 10 bits.
const targets = [
  { v: 'h264', at8: 'avc1.640028', at10: null },
  { v: 'vp9', at8: 'vp09.00.40.08', at10: 'vp09.02.40.10' },
  { v: 'av1', at8: 'av01.0.08M.08', at10: 'av01.0.08M.10' },
  { v: 'hevc', at8: 'hvc1.1.6.L120.90', at10: 'hvc1.2.4.L120.90' },
] as const

// A re-encode for a page is not asked above this height: a page's picture is
// rarely taller, and every encoder keeps up with less.
export const maxHeight = 1080

// videoPlan is how to ask for the video, or null when the browser can be
// given neither the file's own nor a codec the server encodes. banned are
// the choices that failed on this file, which are not taken again.
export function videoPlan(
  video: NonNullable<MediaFile['video']>,
  can: Can,
  server: string[],
  banned: ReadonlySet<VideoPlan['v']> = new Set(),
): VideoPlan | null {
  if (!banned.has('copy') && decodes(can, 'video', video.mp4_codecs)) return { v: 'copy' }
  for (const t of targets) {
    if (banned.has(t.v) || !server.includes(t.v)) continue
    if (!can(type('video', t.at8))) continue
    const plan: VideoPlan = { v: t.v }
    if (t.at10 && (video.bit_depth ?? 8) > 8 && !can(type('video', t.at10))) plan.depth = 8
    if (video.height > maxHeight) plan.max_h = maxHeight
    return plan
  }
  return null
}

export type AudioPlan = 'copy' | 'aac'

// audioPlan is how to ask for one audio track.
export function audioPlan(track: MediaFile['audio'][number], can: Can, banned: ReadonlySet<AudioPlan> = new Set()): AudioPlan | null {
  if (!banned.has('copy') && decodes(can, 'audio', track.mp4_codecs)) return 'copy'
  return banned.has('aac') ? null : 'aac'
}
