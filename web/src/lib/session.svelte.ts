// SPDX-License-Identifier: GPL-3.0-or-later
// Who is signed in on this browser, and who this tab shows (DS1;
// docs/02-architecture.md, section 10).
import { api, type SignedIn } from './api.ts'
import { chosen, parsePeople, peopleKey, personKey, personPrefix, withPerson, withoutPerson, type Person } from './people.ts'
import { lasting, perTab } from './storage.ts'

function readChoice(): number | null {
  const v = Number(perTab.getItem(personKey))
  return Number.isInteger(v) && v > 0 ? v : null
}

class Session {
  people = $state<Person[]>(parsePeople(lasting.getItem(peopleKey)))
  choice = $state<number | null>(readChoice())
  // Set when the server refused a token this browser kept: the page says
  // the browser was signed out from another device.
  signedOutElsewhere = $state(false)

  current = $derived(chosen(this.people, this.choice))

  constructor() {
    // Another tab signed someone in or out.
    addEventListener('storage', (e) => {
      if (e.key === peopleKey) this.people = parsePeople(e.newValue)
    })
  }

  #save() {
    lasting.setItem(peopleKey, JSON.stringify(this.people))
  }

  choose(id: number | null) {
    this.choice = id
    if (id === null) perTab.removeItem(personKey)
    else perTab.setItem(personKey, String(id))
  }

  add(s: SignedIn) {
    this.people = withPerson(parsePeople(lasting.getItem(peopleKey)), s)
    this.#save()
    this.choose(s.user.id)
    this.signedOutElsewhere = false
  }

  // forget takes a person out of this browser, with what it kept for them.
  // A tab that showed them keeps its choice, which now names no one, so that
  // it asks who is there and does not go over to someone else.
  forget(id: number) {
    this.people = withoutPerson(parsePeople(lasting.getItem(peopleKey)), id)
    this.#save()
    const prefix = personPrefix(id)
    const keys = Array.from({ length: lasting.length }, (_, i) => lasting.key(i))
    for (const k of keys) if (k?.startsWith(prefix)) lasting.removeItem(k)
  }

  // signOut revokes a person's token, then forgets them in this browser.
  async signOut(id: number) {
    const p = this.people.find((x) => x.id === id)
    this.forget(id)
    if (p) await api.logout(p.token).catch(() => {})
  }

  async signOutEveryone() {
    for (const p of [...this.people]) await this.signOut(p.id)
  }

  // update changes what this browser keeps of a person, after an admin
  // renamed them or changed their role.
  update(id: number, change: { name?: string; is_admin?: boolean }) {
    const people = parsePeople(lasting.getItem(peopleKey))
    if (!people.some((p) => p.id === id)) return
    this.people = people.map((p) => (p.id === id ? { ...p, ...change } : p))
    this.#save()
  }

  // refused forgets the person whose token the server refused. The page says
  // so only where it was showing them: another person's token can be refused
  // while this one carries on.
  refused(token: string) {
    const p = this.people.find((x) => x.token === token)
    if (!p) return
    const shown = this.current?.id === p.id
    this.forget(p.id)
    if (shown) this.signedOutElsewhere = true
  }
}

// The spike kept one person under a key of its own: carry it over once.
const old = lasting.getItem('runnel.signedIn')
if (old) {
  try {
    const s = JSON.parse(old) as SignedIn
    if (s?.token && s.user) lasting.setItem(peopleKey, JSON.stringify(withPerson(parsePeople(lasting.getItem(peopleKey)), s)))
  } catch {
    // nothing to carry
  }
  lasting.removeItem('runnel.signedIn')
}

export const session = new Session()
