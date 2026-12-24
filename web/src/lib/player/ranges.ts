// SPDX-License-Identifier: GPL-3.0-or-later
// What a media element or a source buffer says it holds, as TimeRanges.

export interface Ranges {
  length: number
  start: (i: number) => number
  end: (i: number) => number
}

// A gap this small between a place and what is held is not one: a stream's
// first frame is not at the second asked for.
const slack = 0.3

// covers says that a place is held, with a little more in front of it.
export function covers(r: Ranges, t: number): boolean {
  for (let i = 0; i < r.length; i++) if (t >= r.start(i) - 0.05 && t <= r.end(i) - 0.25) return true
  return false
}

// at is the index of the range that holds a place or begins just after it,
// or else of the first that begins after it, or -1.
function at(r: Ranges, t: number): number {
  for (let i = 0; i < r.length; i++) if (r.end(i) > t - slack) return i
  return -1
}

// startAfter is where the range at a place begins, or null.
export function startAfter(r: Ranges, t: number): number | null {
  const i = at(r, t)
  return i < 0 ? null : r.start(i)
}

// endAfter is where the range at a place ends, or null.
export function endAfter(r: Ranges, t: number): number | null {
  const i = at(r, t)
  return i < 0 ? null : r.end(i)
}
