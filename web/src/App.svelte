<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The web interface: which page an address shows, for whom
     (docs/18-web-interface.md). -->
<script lang="ts">
  import { tick } from 'svelte'
  import Shell from './components/Shell.svelte'
  import Banner from './components/Banner.svelte'
  import SignIn from './pages/SignIn.svelte'
  import Who from './pages/Who.svelte'
  import Setup from './pages/Setup.svelte'
  import Home from './pages/Home.svelte'
  import Libraries from './pages/Libraries.svelte'
  import Library from './pages/Library.svelte'
  import NotFound from './pages/NotFound.svelte'
  import AdminsOnly from './pages/AdminsOnly.svelte'
  import { api, hooks, type ServerInfo } from './lib/api.ts'
  import { route } from './lib/router.ts'
  import { here } from './lib/location.svelte.ts'
  import { session } from './lib/session.svelte.ts'
  import { libraries } from './lib/libraries.svelte.ts'
  import { connection } from './lib/connection.svelte.ts'

  hooks.refused = (token) => session.refused(token)

  let server = $state<ServerInfo | null>(null)

  async function loadServer() {
    try {
      server = await api.server()
    } catch {
      setTimeout(loadServer, 5000)
    }
  }
  loadServer()

  const r = $derived(route(here.path))
  const open = $derived(r.page === 'sign-in' || r.page === 'setup' || r.page === 'who')

  // Send the person where they can go: the first run while the server has
  // no one, sign-in while this browser holds no one, the picker while this
  // tab has chosen no one of several.
  $effect(() => {
    if (!server) return
    const back = here.path + here.query.toString().replace(/^(?=.)/, '?')
    if (!server.setup_done) {
      if (r.page !== 'setup') here.go('/setup', { replace: true })
    } else if (r.page === 'setup') {
      here.go('/', { replace: true })
    } else if (session.signedOutElsewhere && r.page !== 'sign-in') {
      here.go('/sign-in', { replace: true })
    } else if (!session.people.length && r.page !== 'sign-in') {
      here.go(back === '/' ? '/sign-in' : `/sign-in?next=${encodeURIComponent(back)}`, { replace: true })
    } else if (!session.current && !open) {
      here.go(back === '/' ? '/who' : `/who?next=${encodeURIComponent(back)}`, { replace: true })
    }
  })

  $effect(() => {
    void session.current
    libraries.load()
  })

  const titles: Record<string, string> = { home: 'Home', 'sign-in': 'Sign in', who: "Who's watching", setup: 'Set up', libraries: 'Libraries' }
  $effect(() => {
    const name = r.page === 'library' ? libraries.list.find((l) => l.id === r.id)?.name : titles[r.page]
    document.title = [name, server?.name, 'Runnel'].filter(Boolean).join(' · ')
  })

  // After moving to another page, focus its heading, so that a screen reader
  // reads where the person is.
  let first = true
  $effect(() => {
    void here.path
    if (first) {
      first = false
      return
    }
    tick().then(() => document.querySelector<HTMLElement>('main h1[tabindex="-1"]')?.focus())
  })
</script>

{#if !server}
  {#if connection.away}
    <main class="wait"><Banner away>Can't reach the server. Trying again every few seconds.</Banner></main>
  {/if}
{:else if r.page === 'setup'}
  <Setup />
{:else if r.page === 'sign-in'}
  <SignIn {server} />
{:else if r.page === 'who'}
  <Who />
{:else if session.current}
  <Shell>
    {#if r.page === 'home'}
      <Home />
    {:else if r.page === 'libraries'}
      <Libraries />
    {:else if r.page === 'library'}
      {#key r.id}<Library id={r.id} />{/key}
    {:else if r.page === 'server' && !session.current.is_admin}
      <AdminsOnly server={server.name} />
    {:else}
      <NotFound />
    {/if}
  </Shell>
{/if}

<style>
  .wait {
    max-width: 640px;
    margin: var(--space-16) auto;
    padding: var(--space-4);
  }
</style>
