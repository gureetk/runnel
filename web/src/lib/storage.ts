// SPDX-License-Identifier: GPL-3.0-or-later
// The browser's storage, where it can be had. A browser set to block what
// sites keep throws at the first touch of it, and the page must still come
// up: what it would have kept then lasts as long as the tab.

// memory is a Storage that keeps nothing past the page.
export function memory(): Storage {
  const kept = new Map<string, string>()
  return {
    get length() {
      return kept.size
    },
    key: (i) => [...kept.keys()][i] ?? null,
    getItem: (k) => kept.get(k) ?? null,
    setItem: (k, v) => void kept.set(k, String(v)),
    removeItem: (k) => void kept.delete(k),
    clear: () => kept.clear(),
  }
}

// usable is the browser's storage, or one in memory where the browser's
// refuses to be had or written.
export function usable(get: () => Storage): Storage {
  try {
    const s = get()
    s.setItem('runnel.probe', '1')
    s.removeItem('runnel.probe')
    return s
  } catch {
    return memory()
  }
}

// What outlives the tab, and what is the tab's own.
export const lasting = usable(() => localStorage)
export const perTab = usable(() => sessionStorage)
