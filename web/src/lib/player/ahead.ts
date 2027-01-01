// SPDX-License-Identifier: GPL-3.0-or-later
// Getting a playback's parts ready while its page is open, before Play is
// pressed: the server reads the file's head and writes its subtitle tracks,
// and the browser fetches a styled track's fonts (docs/04-api.md, sections
// 7.5 and 7.9; D67). None of it is needed, so nothing is said when it fails.
import { api, type Detail } from '../api.ts'
import { drawable, levelsOf, pickAudio, pickSubtitle, startAt } from './pick.ts'
import { fetchAhead } from './tracks.ts'

// ahead prepares what Play on this item would start, and returns what stops
// waiting for it.
export function ahead(token: string, d: Detail): (() => void) | undefined {
  const at = startAt(d)
  const file = at?.version.files[at.part]
  if (!at || !file?.available) return
  const stop = new AbortController()
  api.prepare(token, file.id, { mode: 'direct', start_ms: Math.round(at.atMs), extract: drawable(file).length > 0 }).catch(() => {})
  const levels = levelsOf(d)
  fetchAhead(token, file, pickSubtitle(file, levels, pickAudio(file, levels)), stop.signal)
  return () => stop.abort()
}
