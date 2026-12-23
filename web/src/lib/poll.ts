// SPDX-License-Identifier: GPL-3.0-or-later
// Asking again every few seconds: the next time is counted from the answer,
// so that a slow server is not asked again while it still answers, and
// nothing is asked while the page is hidden.

// How long an answer is waited for before the next time is counted anyway: a
// call on a connection that has gone quiet may never end.
export const patience = 30_000

// poll runs load now and then ms after each time it has ended. The function
// it returns stops it.
export function poll(load: () => unknown, ms: number, hidden: () => boolean = () => document.hidden): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined
  let stopped = false
  async function run() {
    if (!hidden()) {
      let waited: ReturnType<typeof setTimeout> | undefined
      // What failed is load's to say; the next time comes all the same.
      await Promise.race([
        Promise.resolve()
          .then(load)
          .catch(() => {}),
        new Promise((done) => (waited = setTimeout(done, patience))),
      ])
      clearTimeout(waited)
    }
    if (!stopped) timer = setTimeout(run, ms)
  }
  void run()
  return () => {
    stopped = true
    clearTimeout(timer)
  }
}
