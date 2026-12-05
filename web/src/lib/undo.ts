// SPDX-License-Identifier: GPL-3.0-or-later
// Undo of a mark (docs/04-api.md, section 7.7): what the mark replaced goes
// back, at most 2000 entries to a request, and only for the items whose
// state was not written after the mark, as another device's report does.
import { api, type Marked, type Previous } from './api.ts'

// batch is the most states the server takes in one request.
export const batch = 2000

// undo puts back the states a mark replaced. It resolves to those it put
// back, and the ids of the items it left, whose state had changed since.
export async function undo(token: string, m: Marked): Promise<{ put: Previous[]; left: number[] }> {
  const left = new Set<number>()
  for (let i = 0; i < m.previous.length; i += batch) {
    const r = await api.restore(token, m.previous.slice(i, i + batch), m.seq)
    for (const id of r.skipped) left.add(id)
  }
  return { put: m.previous.filter((p) => !left.has(p.item_id)), left: [...left] }
}
