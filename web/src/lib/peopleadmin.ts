// SPDX-License-Identifier: GPL-3.0-or-later
// The words of People and devices (docs/18-web-interface.md, section 5):
// a person's devices and role, and the devices waiting with a code. Pure,
// so that it is tested without a browser.
import type { AdminUser, Pairing } from './api.ts'
import { n } from './admin.ts'

export const role = (u: Pick<AdminUser, 'is_admin'>): string => (u.is_admin ? 'Admin' : 'Person')

// devices is "3 devices", "1 device", "None".
export function devices(count: number): string {
  if (!count) return 'None'
  return `${n(count)} ${count === 1 ? 'device' : 'devices'}`
}

// waiting is the banner's line for the devices waiting with a code. The
// codes themselves are not shown: a code is approved by someone who reads
// it on the device's own screen (docs/04-api.md, section 3.3).
export function waiting(p: Pick<Pairing, 'device'>[]): string {
  if (!p.length) return ''
  if (p.length === 1) return `${p[0].device.name} is waiting to sign in with a code.`
  const names = p.map((x) => x.device.name)
  return `${n(p.length)} devices are waiting to sign in with a code: ${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}.`
}

// lastAdmin says whether a person is the server's only admin, who can be
// neither removed nor made a person (section 8.6, last_admin).
export function lastAdmin(u: Pick<AdminUser, 'id' | 'is_admin'>, all: Pick<AdminUser, 'is_admin'>[]): boolean {
  return u.is_admin && all.filter((x) => x.is_admin).length === 1
}

// libraryAccess is what the People table's Libraries column shows: "All" for
// admins and people on all libraries, or "2 of 4" for a picked list.
export function libraryAccess(u: Pick<AdminUser, 'is_admin' | 'libraries'>, total: number): string {
  if (u.is_admin || u.libraries === null) return 'All'
  return `${n(u.libraries.length)} of ${n(total)}`
}

// libraryPayload is the libraries value sent on POST or PATCH /admin/users:
// null for all libraries, or the picked ids sorted with no duplicates.
export function libraryPayload(all: boolean, chosen: readonly number[]): number[] | null {
  if (all) return null
  return [...new Set(chosen)].sort((a, b) => a - b)
}
