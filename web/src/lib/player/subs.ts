// SPDX-License-Identifier: GPL-3.0-or-later
// Subtitle tracks as the server gives them, ASS files (docs/04-api.md,
// section 7.9). A plain track, converted from SubRip and the like, is read
// here and drawn by the page. A styled one is drawn by libass, after the
// person's size and position are written into its styles. Pure.

export interface Run {
  text: string // lines parted by \n
  italic: boolean
}

export interface Cue {
  start: number // seconds
  end: number
  runs: Run[]
  top: boolean
}

// time reads "0:01:02.50".
function time(s: string): number {
  const [h, m, sec] = s.trim().split(':')
  return Number(h) * 3600 + Number(m) * 60 + Number(sec)
}

// plainText is an event's text in runs, without its override blocks but
// for italics, and whether it is put at the top. A drawing is no text.
function plainText(text: string): { runs: Run[]; top: boolean } | null {
  let top = false
  let drawing = false
  let italic = false
  const runs: Run[] = []
  for (const part of text.split(/(\{[^}]*\})/)) {
    if (part.startsWith('{') && part.endsWith('}')) {
      if (/\\an[789](?![0-9])/.test(part)) top = true
      const p = /\\p([0-9]+)/.exec(part)
      if (p) drawing = Number(p[1]) > 0
      const i = /\\i([01])(?![0-9])/.exec(part)
      if (i) italic = i[1] === '1'
    } else if (part && !drawing) runs.push({ text: part.replace(/\\N/gi, '\n').replace(/\\h/g, ' '), italic })
  }
  if (runs.length) {
    runs[0].text = runs[0].text.trimStart()
    runs[runs.length - 1].text = runs[runs.length - 1].text.trimEnd()
  }
  return runs.some((r) => r.text.trim()) ? { runs, top } : null
}

// parseCues reads the events of an ASS file, in the order they start.
export function parseCues(ass: string): Cue[] {
  const cues: Cue[] = []
  let events = false
  let fields: string[] = []
  for (const line of ass.split(/\r?\n/)) {
    if (line.startsWith('[')) {
      events = line.trim() === '[Events]'
      continue
    }
    if (!events) continue
    if (line.startsWith('Format:')) {
      fields = line.slice(7).split(',').map((f) => f.trim())
      continue
    }
    if (!line.startsWith('Dialogue:') || !fields.length) continue
    // The text is the last field, and may itself hold commas.
    const parts = line.slice(9).split(',')
    const at = (name: string) => parts[fields.indexOf(name)]?.trim() ?? ''
    const t = plainText(parts.slice(fields.length - 1).join(','))
    const start = time(at('Start'))
    const end = time(at('End'))
    if (t && Number.isFinite(start) && end > start) cues.push({ start, end, ...t })
  }
  return cues.sort((a, b) => a.start - b.start)
}

// cuesAt are the cues shown at a time.
export function cuesAt(cues: Cue[], t: number): Cue[] {
  const out: Cue[] = []
  for (const c of cues) {
    if (c.start > t) break
    if (c.end > t) out.push(c)
  }
  return out
}

// restyle writes a size and a lift into a styled track: every style's font
// size is scaled, and the margin of each style at the bottom is raised by a
// share of the script's height. Lines that set their own size or place keep
// them.
export function restyle(ass: string, scale: number, lift: number): string {
  if (scale === 1 && lift === 0) return ass
  const height = Number(/^PlayResY:\s*([0-9]+)/m.exec(ass)?.[1] ?? 288)
  const lines = ass.split('\n')
  let styles = false
  let fields: string[] = []
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]
    if (line.startsWith('[')) {
      const head = line.trim()
      styles = head === '[V4+ Styles]' || head === '[V4 Styles]'
      continue
    }
    if (!styles) continue
    if (line.startsWith('Format:')) {
      fields = line.slice(7).split(',').map((f) => f.trim())
      continue
    }
    if (!line.startsWith('Style:') || !fields.length) continue
    const v = line.slice(6).split(',')
    const field = (name: string) => fields.indexOf(name)
    const size = field('Fontsize')
    if (size >= 0 && scale !== 1) v[size] = String(Math.round(Number(v[size]) * scale * 100) / 100)
    const align = Number(v[field('Alignment')])
    // 1 to 3 are the bottom in ASS's numbering and in SSA's.
    const bottom = align >= 1 && align <= 3
    const margin = field('MarginV')
    if (margin >= 0 && lift > 0 && bottom) v[margin] = String(Math.round(Number(v[margin]) + lift * height))
    lines[i] = 'Style:' + v.join(',')
  }
  return lines.join('\n')
}
