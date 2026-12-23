// SPDX-License-Identifier: GPL-3.0-or-later
// The people signed in on this browser, as kept in its storage
// (docs/02-architecture.md, section 10): one entry each, with their token.
// Pure functions, so that they are tested without a browser.
import type { SignedIn } from './api.ts'

export interface Person {
  id: number
  name: string
  is_admin: boolean
  token: string
}

export const peopleKey = 'runnel.people'
export const personKey = 'runnel.person' // in sessionStorage: who this tab shows
// What the browser keeps for one person, besides their entry, is under this
// prefix and goes when they sign out.
export const personPrefix = (id: number) => `runnel.p.${id}.`

export function parsePeople(text: string | null): Person[] {
  try {
    const v = JSON.parse(text ?? '[]')
    if (!Array.isArray(v)) return []
    return v.filter(
      (p): p is Person =>
        p && typeof p.id === 'number' && typeof p.name === 'string' && typeof p.token === 'string' && typeof p.is_admin === 'boolean',
    )
  } catch {
    return []
  }
}

// withPerson adds a sign-in, replacing the same person's earlier entry, and
// keeps the list in the order people were first signed in.
export function withPerson(people: Person[], s: SignedIn): Person[] {
  const p = { id: s.user.id, name: s.user.name, is_admin: s.user.is_admin, token: s.token }
  const i = people.findIndex((x) => x.id === p.id)
  return i < 0 ? [...people, p] : people.map((x, j) => (j === i ? p : x))
}

export function withoutPerson(people: Person[], id: number): Person[] {
  return people.filter((p) => p.id !== id)
}

// chosen is the person a tab shows: the one it chose, while they are signed
// in; with no choice made, the only one, when there is one; nobody otherwise
// (the picker asks). A tab whose person has gone does not go over to another
// by itself, so that nothing is marked as theirs by someone else.
export function chosen(people: Person[], choice: number | null): Person | null {
  if (choice !== null) return people.find((x) => x.id === choice) ?? null
  return people.length === 1 ? people[0] : null
}

// colour is a person's avatar colour, the same on every device.
export function colour(id: number): string {
  return `var(--person-${((((id - 1) % 6) + 6) % 6) + 1})`
}

export function initial(name: string): string {
  return [...name.trim()][0]?.toLocaleUpperCase() ?? '?'
}
