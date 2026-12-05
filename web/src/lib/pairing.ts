// SPDX-License-Identifier: GPL-3.0-or-later
// A pairing code as a person types or pastes it (docs/04-api.md, section
// 3.3): six characters from an alphabet without look-alikes, taken in
// small or capital letters, with spaces or dashes. Pure, so that it is
// tested without a browser.

export const codeLength = 6

// The alphabet has no 0, O, 1, I or L.
const alphabet = /[A-HJKMNP-Z2-9]/

// cleanCode keeps what can be part of a code, in capitals, at most six.
export function cleanCode(typed: string): string {
  let out = ''
  for (const c of typed.toUpperCase()) {
    if (alphabet.test(c)) out += c
    if (out.length === codeLength) break
  }
  return out
}

// boxes are the six boxes of the code as drawn: a character or nothing.
export function boxes(code: string): string[] {
  return Array.from({ length: codeLength }, (_, i) => code[i] ?? '')
}

// signedInAs is the line under "… is signed in": who the device is signed
// in as, and for an admin what it may do, since an admin's device is let
// in to browse and to watch unless it was let in to manage the server too
// (docs/04-api.md, section 3.3; D62).
export function signedInAs(name: string, admin: boolean, full: boolean): string {
  if (!admin) return `As ${name}.`
  return full ? `As ${name}. It can manage the server.` : `As ${name}, to browse and play. It cannot manage the server.`
}
