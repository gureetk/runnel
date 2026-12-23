// SPDX-License-Identifier: GPL-3.0-or-later
// This browser as a device: an id made once and kept, and a name that says
// what it is, such as "Firefox on Linux" (docs/04-api.md, section 3.2).
import type { Device } from './api.ts'
import { lasting } from './storage.ts'

const idKey = 'runnel.device'

// newDeviceID makes 16 random bytes as hex. crypto.randomUUID is not there on
// a plain-HTTP address, crypto.getRandomValues is (D45).
export function newDeviceID(): string {
  const b = new Uint8Array(16)
  crypto.getRandomValues(b)
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
}

// deviceID is this browser's id, made the first time it is asked for.
export function deviceID(store: Storage = lasting): string {
  let id = store.getItem(idKey)
  if (!id || !/^[0-9a-f]{32}$/.test(id)) {
    id = newDeviceID()
    store.setItem(idKey, id)
  }
  return id
}

// deviceName names a browser and its system from its user agent, or says
// "A web browser" when it cannot tell.
export function deviceName(ua: string): string {
  const browser =
    /Edg\//.test(ua) ? 'Edge'
    : /OPR\//.test(ua) ? 'Opera'
    : /Firefox\//.test(ua) ? 'Firefox'
    : /Chrome\//.test(ua) || /CriOS\//.test(ua) ? 'Chrome'
    : /Safari\//.test(ua) ? 'Safari'
    : ''
  const system =
    /iPhone/.test(ua) ? 'iPhone'
    : /iPad/.test(ua) ? 'iPad'
    : /Android/.test(ua) ? 'Android'
    : /CrOS/.test(ua) ? 'ChromeOS'
    : /Mac OS X|Macintosh/.test(ua) ? 'macOS'
    : /Windows/.test(ua) ? 'Windows'
    : /Linux/.test(ua) ? 'Linux'
    : ''
  if (browser && system) return `${browser} on ${system}`
  return browser || (system ? `A web browser on ${system}` : 'A web browser')
}

// thisBrowser is the device a sign-in sends: this browser, and the web
// interface with the server's version, since the server serves it.
export function thisBrowser(version: string): Device {
  return { id: deviceID(), name: deviceName(navigator.userAgent), client: `runnel-web/${version}` }
}
