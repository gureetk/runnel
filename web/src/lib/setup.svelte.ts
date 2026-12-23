// SPDX-License-Identifier: GPL-3.0-or-later
// The first run's steps, and which of them are done (docs/18-web-interface.md,
// section 5). What the server holds says whether a library and the key are
// there; the steps a person went past are kept for the tab only.
import { api, type AdminLibrary, type Settings } from './api.ts'
import type { SetupStep } from './router.ts'
import { server } from './server.svelte.ts'
import { perTab } from './storage.ts'

export const steps: readonly { step: SetupStep; label: string; href: string }[] = [
  { step: '', label: 'Make the first person', href: '/setup' },
  { step: 'library', label: 'Add a library', href: '/setup/library' },
  { step: 'key', label: 'Metadata key', href: '/setup/key' },
  { step: 'encoding', label: 'Check encoding', href: '/setup/encoding' },
  { step: 'done', label: 'Done', href: '/setup/done' },
]

const passedKey = 'runnel.setup'

function readPassed(): SetupStep[] {
  try {
    const v = JSON.parse(perTab.getItem(passedKey) ?? '[]')
    return Array.isArray(v) ? v.filter((x): x is SetupStep => typeof x === 'string') : []
  } catch {
    return []
  }
}

class Setup {
  libraries = $state<AdminLibrary[] | null>(null)
  settings = $state<Settings | null>(null)
  passed = $state<SetupStep[]>(readPassed())

  // load reads what the server holds of the steps.
  async load(token: string) {
    const [l, s] = await Promise.all([api.adminLibraries(token), api.settings(token)])
    this.libraries = l.libraries
    this.settings = s
  }

  // pass records that the person went on past a step, done or skipped.
  pass(step: SetupStep) {
    if (this.passed.includes(step)) return
    this.passed = [...this.passed, step]
    perTab.setItem(passedKey, JSON.stringify(this.passed))
  }

  done(step: SetupStep): boolean {
    switch (step) {
      case '':
        return !!server.info?.setup_done
      case 'library':
        return !!this.libraries?.length
      case 'key':
        return !!this.settings?.tmdb_key.set
      case 'encoding':
        return this.passed.includes('encoding')
    }
    return false
  }
}

export const setup = new Setup()
