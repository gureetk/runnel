<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The web interface: which page an address shows, for whom
     (docs/18-web-interface.md). -->
<script lang="ts">
  import { tick } from 'svelte'
  import Shell from './components/Shell.svelte'
  import Banner from './components/Banner.svelte'
  import SignIn from './pages/SignIn.svelte'
  import Who from './pages/Who.svelte'
  import SetupLayout from './pages/setup/Layout.svelte'
  import SetupPerson from './pages/setup/Person.svelte'
  import SetupLibrary from './pages/setup/Library.svelte'
  import SetupKey from './pages/setup/Key.svelte'
  import SetupEncoding from './pages/setup/Encoding.svelte'
  import SetupDone from './pages/setup/Done.svelte'
  import Home from './pages/Home.svelte'
  import Libraries from './pages/Libraries.svelte'
  import Library from './pages/Library.svelte'
  import HomeRow from './pages/HomeRow.svelte'
  import Search from './pages/Search.svelte'
  import Genre from './pages/Genre.svelte'
  import Item from './pages/item/Item.svelte'
  import Person from './pages/Person.svelte'
  import MyList from './pages/MyList.svelte'
  import Settings from './pages/settings/Settings.svelte'
  import Pair from './pages/Pair.svelte'
  import { cleanCode } from './lib/pairing.ts'
  import NotFound from './pages/NotFound.svelte'
  import AdminsOnly from './pages/AdminsOnly.svelte'
  import { hooks } from './lib/api.ts'
  import { route } from './lib/router.ts'
  import { here } from './lib/location.svelte.ts'
  import { crumbs } from './lib/browse.ts'
  import { session } from './lib/session.svelte.ts'
  import { libraries } from './lib/libraries.svelte.ts'
  import { connection } from './lib/connection.svelte.ts'
  import { server } from './lib/server.svelte.ts'
  import { setup, steps } from './lib/setup.svelte.ts'
  import { pageName } from './lib/title.svelte.ts'
  import { snack } from './lib/snack.svelte.ts'
  import { clearRememberedPick } from './lib/pick.ts'
  import { settingsNames } from './lib/settings.ts'
  import { adminPages } from './lib/adminpages.ts'

  hooks.refused = (token) => session.refused(token)
  server.load()

  // What the snackbar says, its Undo and Home's pick skip are about the person who was here.
  const who = $derived(session.current?.id)
  $effect(() => {
    void who
    snack.hide()
    clearRememberedPick()
  })

  const r = $derived(route(here.path))
  // The first run's first step is the one page open to someone who is not
  // signed in, beside sign-in and the picker; its other steps are an admin's.
  const firstStep = $derived(r.page === 'setup' && r.step === '')
  const open = $derived(r.page === 'sign-in' || r.page === 'who' || firstStep)

  // Send the person where they can go: the first run while the server has
  // no one, sign-in while this browser holds no one, the picker while this
  // tab has chosen no one of several.
  $effect(() => {
    const info = server.info
    if (!info) return
    const back = here.path + here.query.toString().replace(/^(?=.)/, '?')
    if (!info.setup_done) {
      if (!firstStep) here.go('/setup', { replace: true })
    } else if (firstStep) {
      here.go('/', { replace: true })
    } else if (session.signedOutElsewhere && r.page !== 'sign-in') {
      here.go('/sign-in', { replace: true })
    } else if (r.page === 'pair' && !session.people.length) {
      // /pair signs in on its own address, and stays there.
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

  // The first run's later steps read what the server holds of them.
  $effect(() => {
    const p = session.current
    if (r.page === 'setup' && p?.is_admin) setup.load(p.token).catch(() => {})
  })

  const titles: Record<string, string> = { pair: 'Let a device sign in', home: 'Home', 'sign-in': 'Sign in', who: "Who's watching", libraries: 'Libraries', search: 'Search', 'my-list': 'My list' }
  const rowTitles: Record<string, string> = { continue: 'Continue watching', 'next-up': 'Next up', recent: 'Recently added' }
  // A folder of home videos is named before its library.
  function libraryName(id: number): string | undefined {
    const l = libraries.list.find((l) => l.id === id)
    const folder = l?.kind === 'videos' ? crumbs(here.query.get('folder') ?? '').at(-1)?.name : undefined
    return folder && l ? `${folder} · ${l.name}` : l?.name
  }
  $effect(() => {
    const name =
      r.page === 'library' ? libraryName(r.id)
      : r.page === 'setup' ? steps.find((s) => s.step === r.step)?.label
      : r.page === 'genre' ? r.name
      : r.page === 'home-row' ? rowTitles[r.row]
      : r.page === 'item' || r.page === 'person' || r.page === 'play' ? pageName.text
      : r.page === 'server' ? (!session.current?.is_admin ? undefined : r.rest.length ? pageName.text : adminPages.find((p) => p.key === r.section)?.name)
      : r.page === 'settings' ? (r.section ? `${settingsNames[r.section]} · Settings` : 'Settings')
      : titles[r.page]
    document.title = [name, server.info?.name, 'Runnel'].filter(Boolean).join(' · ')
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
    // A page that puts the focus in its own search field keeps it there, and
    // so does a part of a page that moves the focus itself (data-keep-focus).
    tick().then(() => {
      if (document.activeElement?.hasAttribute('data-search') || document.activeElement?.closest('[data-keep-focus]')) return
      // Without scrolling: where the page is scrolled to is here's to say.
      document.querySelector<HTMLElement>('main h1[tabindex="-1"]')?.focus({ preventScroll: true })
    })
  })
</script>

{#if !server.info}
  {#if connection.away}
    <main class="wait"><Banner away>Can't reach the server. Trying again every few seconds.</Banner></main>
  {/if}
{:else if firstStep}
  <SetupLayout step=""><SetupPerson /></SetupLayout>
{:else if r.page === 'sign-in'}
  <SignIn server={server.info} />
{:else if r.page === 'who'}
  <Who />
{:else if r.page === 'pair' && session.current}
  <Pair />
{:else if r.page === 'pair' && !session.people.length}
  {@const code = cleanCode(here.query.get('code') ?? '')}
  <SignIn
    server={server.info}
    title="Sign in to approve"
    line={code ? `A device is waiting with code ${code}. Sign in, and you’ll come straight back here.` : 'A device is waiting to sign in. Sign in, and you’ll come straight back here.'}
    back={here.path + here.query.toString().replace(/^(?=.)/, '?')}
  />
{:else if r.page === 'setup' && session.current?.is_admin}
  <SetupLayout step={r.step}>
    {#key r.step}
      {#if r.step === 'library'}<SetupLibrary />
      {:else if r.step === 'key'}<SetupKey />
      {:else if r.step === 'encoding'}<SetupEncoding />
      {:else}<SetupDone />{/if}
    {/key}
  </SetupLayout>
{:else if session.current && r.page === 'play'}
  <!-- The player has the whole window, and is a script of its own, fetched
       when something is first played. -->
  {#key `${session.current.id}:${r.id}:${here.query}`}
    {#await import('./pages/player/Player.svelte') then player}
      <player.default id={r.id} />
    {:catch}
      <main class="wait"><Banner action="Try again" onaction={() => location.reload()}>The player could not be loaded.</Banner></main>
    {/await}
  {/key}
{:else if session.current}
  <Shell>
    {#if r.page === 'home'}
      <Home />
    {:else if r.page === 'libraries'}
      <Libraries />
    {:else if r.page === 'library'}
      {#key r.id}<Library id={r.id} />{/key}
    {:else if r.page === 'home-row'}
      {#key r.row}<HomeRow row={r.row} />{/key}
    {:else if r.page === 'search'}
      <Search />
    {:else if r.page === 'genre'}
      {#key r.name}<Genre name={r.name} />{/key}
    {:else if r.page === 'item'}
      {#key r.id}<Item id={r.id} />{/key}
    {:else if r.page === 'person'}
      {#key r.id}<Person id={r.id} />{/key}
    {:else if r.page === 'my-list'}
      <MyList />
    {:else if r.page === 'settings'}
      <Settings section={r.section} />
    {:else if r.page === 'server' && session.current.is_admin}
      <!-- The administration pages are their own script, fetched when one is first opened. -->
      {#await import('./pages/admin/Admin.svelte') then admin}
        <admin.default section={r.section} rest={r.rest} />
      {:catch}
        <Banner action="Try again" onaction={() => location.reload()}>This page could not be loaded.</Banner>
      {/await}
    {:else if (r.page === 'server' || r.page === 'setup') && !session.current.is_admin}
      <AdminsOnly server={server.info.name} />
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
