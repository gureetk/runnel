// SPDX-License-Identifier: GPL-3.0-or-later
// What a file is, as the item pages say it: the info chips and the
// sections of File details (docs/18-web-interface.md, section 5, A film).
// Pure, so that it is tested without a browser.
import type { MediaFile } from './api.ts'
import { duration } from './cards.ts'

const codecs: Record<string, string> = {
  h264: 'H.264', hevc: 'HEVC', av1: 'AV1', vp9: 'VP9', vp8: 'VP8', mpeg2video: 'MPEG-2', mpeg4: 'MPEG-4', vc1: 'VC-1',
  aac: 'AAC', ac3: 'Dolby Digital', eac3: 'Dolby Digital Plus', truehd: 'Dolby TrueHD', dts: 'DTS', flac: 'FLAC', opus: 'Opus',
  mp3: 'MP3', vorbis: 'Vorbis', pcm_s16le: 'PCM', pcm_s24le: 'PCM', alac: 'ALAC',
  ass: 'ASS', ssa: 'SSA', subrip: 'SRT', srt: 'SRT', hdmv_pgs_subtitle: 'PGS', dvd_subtitle: 'VobSub', mov_text: 'Text', webvtt: 'WebVTT',
}
const containers: Record<string, string> = { matroska: 'Matroska', mp4: 'MP4', mov: 'QuickTime', avi: 'AVI', mpegts: 'MPEG-TS', webm: 'WebM' }

// ISO 639-2 codes as files carry them, to the codes a browser names.
const iso: Record<string, string> = {
  eng: 'en', jpn: 'ja', fre: 'fr', fra: 'fr', ger: 'de', deu: 'de', spa: 'es', ita: 'it', por: 'pt', rus: 'ru', chi: 'zh', zho: 'zh',
  kor: 'ko', dut: 'nl', nld: 'nl', swe: 'sv', nor: 'no', nob: 'nb', dan: 'da', fin: 'fi', pol: 'pl', tur: 'tr', ara: 'ar', hin: 'hi',
  heb: 'he', gre: 'el', ell: 'el', cze: 'cs', ces: 'cs', hun: 'hu', tha: 'th', vie: 'vi', ind: 'id', ukr: 'uk', rum: 'ro', ron: 'ro',
}

export function language(code: string | null | undefined): string | null {
  if (!code || code === 'und') return null
  const two = iso[code] ?? (code.length === 2 ? code : null)
  if (!two) return code.toUpperCase()
  try {
    return new Intl.DisplayNames(['en'], { type: 'language' }).of(two) ?? code
  } catch {
    return code
  }
}

export function codec(c: string | null | undefined): string {
  if (!c) return 'Unknown'
  return codecs[c] ?? c.toUpperCase()
}

// resolution names a picture by its height as people do: 2160p is 4K.
export function resolution(w: number, h: number): string {
  if (w >= 3200 || h >= 2000) return '4K'
  if (w >= 1800 || h >= 1000) return '1080p'
  if (w >= 1200 || h >= 700) return '720p'
  return `${h}p`
}

export function channels(n: number | null | undefined, layout?: string | null): string | null {
  if (!n) return null
  if (n === 1) return 'Mono'
  if (n === 2) return 'Stereo'
  if (n === 6) return '5.1'
  if (n === 8) return '7.1'
  return layout ?? `${n} channels`
}

// range names a picture's dynamic range.
export function range(hdr: string | null | undefined): string {
  if (!hdr) return 'SDR'
  return ({ hdr10: 'HDR10', hdr10plus: 'HDR10+', dv: 'Dolby Vision', hlg: 'HLG' } as Record<string, string>)[hdr] ?? hdr.toUpperCase()
}

// rangeFacts is the range with what stands behind it, for File details:
// "Dolby Vision, profile 8.1 · PQ", "HDR10+ · PQ", "HLG".
export function rangeFacts(v: NonNullable<MediaFile['video']>): string {
  const name = v.hdr10plus && v.hdr === 'hdr10' ? 'HDR10+' : range(v.hdr)
  const dv = v.dv_profile ? `${name}, profile ${v.dv_profile}${v.dv_compat ? `.${v.dv_compat}` : ''}` : name
  const transfer = v.transfer === 'pq' ? 'PQ' : v.transfer === 'hlg' && v.hdr !== 'hlg' ? 'HLG' : null
  return [dv, v.hdr10plus && v.hdr !== 'hdr10' ? 'HDR10+' : null, transfer].filter(Boolean).join(' · ')
}

// chips are the info chips of an item's main version, in the order the
// pages draw them: picture, codec, range, the default audio track's
// channels, "Subtitles" when there are any, and the number of versions when
// there are several.
export function chips(files: MediaFile[], version = 0): string[] {
  const all = versions(files)
  const main = all[version]?.files[0] ?? files[0]
  if (!main) return []
  const out: string[] = []
  const v = main.video
  if (v) out.push(resolution(v.width, v.height), codec(v.codec), v.hdr10plus && v.hdr === 'hdr10' ? 'HDR10+' : range(v.hdr))
  const a = main.audio.find((t) => t.default) ?? main.audio[0]
  const ch = channels(a?.channels, a?.layout)
  if (ch) out.push(ch)
  if (main.subtitles.length) out.push('Subtitles')
  if (all.length > 1) out.push(`${all.length} versions`)
  return out
}

export function size(bytes: number): string {
  if (bytes >= 1e9) return `${(bytes / 1e9).toFixed(1)} GB`
  if (bytes >= 1e6) return `${Math.round(bytes / 1e6)} MB`
  return `${Math.max(1, Math.round(bytes / 1e3))} kB`
}

export function clockTime(ms: number): string {
  const s = Math.round(ms / 1000)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

export interface Version {
  // label is the version's label, empty for the main version, which a page
  // names by its picture or "Version 1".
  label: string
  files: MediaFile[]
  line: string
}

// versions groups an item's files into its versions, each with its parts.
export function versions(files: MediaFile[]): Version[] {
  const by = new Map<string, MediaFile[]>()
  for (const f of files) {
    const k = f.label ?? ''
    by.set(k, [...(by.get(k) ?? []), f])
  }
  return [...by].map(([label, fs]) => {
    const v = fs[0].video
    const total = fs.reduce((n, f) => n + (f.duration_ms ?? 0), 0)
    const line = [v ? resolution(v.width, v.height) : null, total ? duration(total) : null, fs.length > 1 ? `${fs.length} parts` : null]
      .filter(Boolean)
      .join(' · ')
    return { label, files: fs, line }
  })
}

export interface Section {
  heading: string
  rows: [string, string][]
}

// details are File details' sections for one version (its first part).
export function details(f: MediaFile): Section[] {
  const out: Section[] = []
  const v = f.video
  if (v) {
    const rows: [string, string][] = [
      ['Resolution', `${v.width} × ${v.height}`],
      ['Codec', [[codec(v.codec), v.profile].filter(Boolean).join(' '), v.bit_depth ? `${v.bit_depth}-bit` : null].filter(Boolean).join(', ')],
      ['Range', rangeFacts(v)],
    ]
    if (v.fps) rows.push(['Frame rate', `${Number(v.fps.toFixed(3))} fps`])
    out.push({ heading: 'Video', rows })
  }
  if (f.audio.length) {
    out.push({
      heading: 'Audio',
      rows: f.audio.map((a, i) => [
        `Track ${i + 1}`,
        [language(a.lang) ?? 'Unknown language', a.title, codec(a.codec), channels(a.channels, a.layout), a.default ? 'Default' : null, a.external_id ? 'Beside the file' : null]
          .filter(Boolean)
          .join(' · '),
      ]),
    })
  }
  if (f.subtitles.length) {
    out.push({
      heading: 'Subtitles',
      rows: f.subtitles.map((s, i) => [
        `Track ${i + 1}`,
        [language(s.lang) ?? 'Unknown language', s.title, codec(s.codec), s.forced ? 'Forced' : null, s.hearing_impaired ? 'SDH' : null, s.default ? 'Default' : null, s.external_id ? 'Beside the file' : null]
          .filter(Boolean)
          .join(' · '),
      ]),
    })
  }
  const file: [string, string][] = [['Container', containers[f.container ?? ''] ?? f.container ?? 'Unknown']]
  if (f.size) file.push(['Size', size(f.size)])
  if (f.duration_ms) file.push(['Duration', clockTime(f.duration_ms)])
  if (f.bit_rate) file.push(['Bit rate', `${(f.bit_rate / 1e6).toFixed(1)} Mb/s`])
  if (f.chapters?.length) file.push(['Chapters', String(f.chapters.length)])
  if (!f.available) file.push(['State', 'Away: its disk or folder cannot be reached'])
  out.push({ heading: 'File', rows: file })
  return out
}

// versionName is what File details calls a version: its label, or
// "Version 2" for one without.
export function versionName(v: Version, i: number): string {
  return v.label || `Version ${i + 1}`
}
