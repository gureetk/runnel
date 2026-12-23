// SPDX-License-Identifier: GPL-3.0-or-later
// Played, unplayed and My list, from any page, with Undo
// (docs/04-api.md, sections 4.7 and 7.7). The cards on screen register
// here, so that a change shows on every card of the item at once.
import { api, ApiError, type Card, type Marked, type Previous } from './api.ts'
import { session } from './session.svelte.ts'
import { snack } from './snack.svelte.ts'
import { undo } from './undo.ts'
import type { Person } from './people.ts'

const shown = new Map<number, Set<Card>>()

// register keeps a card on screen in step with marks made anywhere; the
// function it returns forgets it.
export function register(c: Card): () => void {
  let set = shown.get(c.id)
  if (!set) shown.set(c.id, (set = new Set()))
  set.add(c)
  return () => {
    set.delete(c)
    if (!set.size) shown.delete(c.id)
  }
}

// seen is a card of the item on screen, if there is one: what an item's
// page draws before its detail arrives (D36).
export function seen(id: number): Card | undefined {
  const set = shown.get(id)
  return set ? set.values().next().value : undefined
}

// patch changes every card of an item on screen.
export function patch(id: number, f: (c: Card) => void) {
  for (const c of shown.get(id) ?? []) f(c)
}

// changed counts the marks made, so that a page can ask again for what a
// mark may change beyond the item's own cards, such as a series' counts.
export const marks = $state({ changed: 0 })

function applyState(p: Previous) {
  patch(p.item_id, (c) => {
    if (c.state)
      c.state = {
        position_ms: p.position_ms,
        played: p.played,
        play_count: p.play_count,
        last_played_at: p.last_played_at,
        file_id: p.file_id ?? c.state.file_id,
      }
  })
}

// After a mark, the cards of each item changed show the new state.
function applyMark(ids: number[], on: boolean) {
  for (const id of ids)
    patch(id, (c) => {
      if (c.state) c.state = { ...c.state, played: on, position_ms: 0 }
      else if (c.counts?.episodes !== undefined) c.counts = { ...c.counts, unplayed: on ? 0 : c.counts.episodes }
    })
}

// A mark is one person's, and so is its Undo: each keeps who made it. When
// someone else is at the browser by the time the server answers, neither
// the cards on screen nor the snackbar are changed: they are the other
// person's by then.
function marker(): Person {
  const p = session.current
  if (!p) throw new ApiError(401, 'unauthorized', 'No one is signed in.')
  return p
}
const still = (p: Person) => session.current?.id === p.id

// restore sends back what a mark replaced, except for the items that
// changed since, such as by another device's report. It resolves to how
// many it left.
async function restore(who: Person, m: Marked): Promise<number> {
  const r = await undo(who.token, m)
  if (still(who)) {
    for (const p of r.put) applyState(p)
    marks.changed++
  }
  return r.left.length
}

// setPlayed marks one item, or several by id, as played or not, and offers
// Undo when anything changed. It resolves to what was replaced.
export async function setPlayed(ids: number | number[], on: boolean, what: string): Promise<Previous[]> {
  const who = marker()
  const r = Array.isArray(ids) ? await api.playedMany(who.token, ids, on) : await api.played(who.token, ids, on)
  const prev = r?.previous ?? []
  const seq = r?.seq ?? 0
  if (!still(who)) return prev
  applyMark(Array.isArray(ids) ? ids : [ids], on)
  for (const p of prev) patch(p.item_id, (c) => c.state && (c.state = { ...c.state, played: on, position_ms: 0 }))
  marks.changed++
  if (prev.length) {
    snack.show(`${what} ${on ? 'marked as played' : 'marked as unplayed'}`, {
      label: 'Undo',
      run: () => {
        restore(who, { previous: prev, seq }).then(
          (left) => still(who) && snack.show(left ? 'Put back, except what has changed since' : 'Put back as it was'),
          () => still(who) && snack.show("Couldn't undo. Try again."),
        )
      },
    })
  }
  return prev
}

// setListed puts an item on My list or takes it off, with Undo. by is who
// made the change that is being undone.
export async function setListed(id: number, on: boolean, undo = true, by?: Person): Promise<void> {
  const who = by ?? marker()
  await api.list(who.token, id, on)
  if (!still(who)) return
  const now = Date.now()
  patch(id, (c) => (c.listed_at = on ? now : undefined))
  marks.changed++
  snack.show(
    on ? 'Added to My list' : 'Removed from My list',
    undo
      ? { label: 'Undo', run: () => setListed(id, !on, false, who).catch(() => still(who) && snack.show("Couldn't undo. Try again.")) }
      : undefined,
  )
}
