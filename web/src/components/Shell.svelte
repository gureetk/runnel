<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The frame of every page once someone is signed in: the navigation rail,
     or under 600 px a top bar and a bottom bar, and the content with the
     banners that say what is wrong right now. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Banner from './Banner.svelte'
  import Icon from './Icon.svelte'
  import PersonMenu from './PersonMenu.svelte'
  import Snackbar from './Snackbar.svelte'
  import CardMenu from './CardMenu.svelte'
  import { home, library as libraryShape, list, search, server as serverIcon, settings } from '../lib/icons.ts'
  import { session } from '../lib/session.svelte.ts'
  import { kindIcon } from '../lib/words.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { connection } from '../lib/connection.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { theme } from '../lib/theme.svelte.ts'
  import iconLagoon from '../brand/runnel-icon-lagoon-simple.svg'
  import iconPaper from '../brand/runnel-icon-paper-simple.svg'

  let { children }: { children: Snippet } = $props()

  // At most five libraries by name, fewer in a short window; beyond that one
  // Libraries item (WB2). The rest of the rail takes 552 px: the icon, Home,
  // My list, Search, Settings and the avatar; and 64 more for an admin's
  // Server item.
  let height = $state(innerHeight)
  const admin = $derived(!!session.current?.is_admin)
  const fit = $derived(Math.max(1, Math.min(5, Math.floor((height - 552 - (admin ? 64 : 0)) / 64))))
  const byName = $derived(libraries.list.length <= fit)

  // "/" goes to search from anywhere but a field: the page's own search
  // field when it has one, else the Search page.
  function slash(e: KeyboardEvent) {
    if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return
    const t = e.target as HTMLElement
    if (t.closest('input, textarea, select, [contenteditable]')) return
    e.preventDefault()
    const field = document.querySelector<HTMLInputElement>('main [data-search]')
    if (field && field.offsetParent) field.focus()
    else here.go('/search')
  }

  function active(href: string): boolean {
    if (href === '/') return here.path === '/'
    return here.path === href || here.path.startsWith(href + '/')
  }
</script>

<svelte:window bind:innerHeight={height} onkeydown={slash} />

<a class="skip" href="#content">Skip to content</a>

<div class="shell">
  <nav class="rail" aria-label="Main">
    <img class="brand" src={theme.current === 'paper' ? iconPaper : iconLagoon} alt="" width="32" height="32" />
    <ul>
      <li>
        <a class="item" href="/" aria-current={active('/') ? 'page' : undefined}>
          <span class="ind"><Icon shape={home} /></span><span class="t-label-s label">Home</span>
        </a>
      </li>
      {#if byName}
        {#each libraries.list as l (l.id)}
          <li>
            <a class="item" href="/library/{l.id}" aria-current={active(`/library/${l.id}`) ? 'page' : undefined}>
              <span class="ind"><Icon shape={kindIcon(l.kind)} /></span><span class="t-label-s label">{l.name}</span>
            </a>
          </li>
        {/each}
      {:else}
        <li>
          <a class="item" href="/libraries" aria-current={active('/libraries') || here.path.startsWith('/library/') ? 'page' : undefined}>
            <span class="ind"><Icon shape={libraryShape} /></span><span class="t-label-s label">Libraries</span>
          </a>
        </li>
      {/if}
      <li>
        <a class="item" href="/my-list" aria-current={active('/my-list') ? 'page' : undefined}>
          <span class="ind"><Icon shape={list} /></span><span class="t-label-s label">My list</span>
        </a>
      </li>
      <li>
        <a class="item" href="/search" aria-current={active('/search') || here.path.startsWith('/genre/') ? 'page' : undefined}>
          <span class="ind"><Icon shape={search} /></span><span class="t-label-s label">Search</span>
        </a>
      </li>
    </ul>
    <div class="foot">
      <a class="item" href="/settings" aria-current={active('/settings') ? 'page' : undefined}>
        <span class="ind"><Icon shape={settings} /></span><span class="t-label-s label">Settings</span>
      </a>
      {#if admin}
        <a class="item" href="/server" aria-current={active('/server') ? 'page' : undefined}>
          <span class="ind"><Icon shape={serverIcon} /></span><span class="t-label-s label">Server</span>
        </a>
      {/if}
      <PersonMenu />
    </div>
  </nav>

  <header class="top">
    <img src={theme.current === 'paper' ? iconPaper : iconLagoon} alt="Runnel" width="32" height="32" />
    <div class="end">
      <a class="settings" href="/settings" aria-label="Settings" title="Settings" aria-current={active('/settings') ? 'page' : undefined}>
        <Icon shape={settings} />
      </a>
      {#if admin}
        <a class="settings" href="/server" aria-label="Server" title="Server" aria-current={active('/server') ? 'page' : undefined}>
          <Icon shape={serverIcon} />
        </a>
      {/if}
      <PersonMenu up />
    </div>
  </header>

  <main id="content" tabindex="-1">
    {#if connection.away}
      <div class="banner">
        <Banner away action="Try now" onaction={() => connection.retry()}>
          Lost touch with the server. Trying again every few seconds; what is on screen stays.
        </Banner>
      </div>
    {/if}
    {@render children()}
  </main>

  <nav class="bottom" aria-label="Main">
    <a class="item" href="/" aria-current={active('/') ? 'page' : undefined}>
      <span class="ind"><Icon shape={home} /></span><span class="t-label-s label">Home</span>
    </a>
    <a class="item" href="/libraries" aria-current={active('/libraries') || here.path.startsWith('/library/') ? 'page' : undefined}>
      <span class="ind"><Icon shape={libraryShape} /></span><span class="t-label-s label">Libraries</span>
    </a>
    <a class="item" href="/my-list" aria-current={active('/my-list') ? 'page' : undefined}>
      <span class="ind"><Icon shape={list} /></span><span class="t-label-s label">My list</span>
    </a>
    <a class="item" href="/search" aria-current={active('/search') || here.path.startsWith('/genre/') ? 'page' : undefined}>
      <span class="ind"><Icon shape={search} /></span><span class="t-label-s label">Search</span>
    </a>
  </nav>
</div>

<Snackbar />
<CardMenu />

<style>
  .skip {
    position: absolute;
    left: var(--space-2);
    top: -100px;
    z-index: 50;
    padding: 8px 16px;
    border-radius: var(--radius-full);
    background: var(--primary);
    color: var(--on-primary);
    font-weight: 600;
    text-decoration: none;
  }
  .skip:focus {
    top: var(--space-2);
  }
  .shell {
    display: grid;
    grid-template-columns: var(--web-rail) minmax(0, 1fr);
    min-height: 100vh;
  }
  .rail {
    position: sticky;
    top: 0;
    /* A sticky rail is a layer of its own: without this the page, which
       comes after it, lies over the menu that opens out of it. */
    z-index: 10;
    height: 100vh;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-3);
    padding: 20px 0;
    background: var(--bg);
  }
  .brand {
    margin-bottom: var(--space-4);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .foot {
    margin-top: auto;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-5);
  }
  .end {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .settings {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 48px;
    height: 48px;
    border-radius: var(--radius-full);
    color: var(--ink-2);
  }
  .settings:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .settings[aria-current='page'] {
    color: var(--ink);
    background: var(--primary-c);
  }
  .settings:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .item {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-1);
    width: 80px;
    color: var(--ink-2);
    text-decoration: none;
  }
  .ind {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 56px;
    height: 32px;
    border-radius: var(--radius-full);
  }
  .item:hover .ind {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .item:focus-visible {
    outline: none;
  }
  .item:focus-visible .ind {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .item[aria-current='page'] {
    color: var(--ink);
  }
  .item[aria-current='page'] .label {
    font-weight: 600;
  }
  .item[aria-current='page'] .ind {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  .label {
    max-width: 80px;
    text-align: center;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  main {
    position: relative;
    min-width: 0;
    padding: var(--space-6) var(--space-8) var(--space-16);
    outline: none;
  }
  .banner {
    position: relative;
    z-index: 2;
    margin-bottom: var(--space-6);
  }
  .top,
  .bottom {
    display: none;
  }
  @media (max-width: 1239px) {
    main {
      padding-left: var(--space-6);
      padding-right: var(--space-6);
    }
  }
  @media (max-width: 599px) {
    .shell {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: auto 1fr auto;
    }
    .rail {
      display: none;
    }
    .top {
      display: flex;
      align-items: center;
      justify-content: space-between;
      height: 64px;
      padding: 0 var(--space-4);
    }
    main {
      padding: var(--space-2) var(--space-4) 96px;
    }
    .bottom {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      z-index: 10;
      display: flex;
      justify-content: space-around;
      height: 80px;
      padding: 12px 8px 16px;
      background: var(--surface-1);
    }
    .bottom .item {
      flex: 1;
      width: auto;
    }
    .bottom .ind {
      width: 64px;
    }
  }
</style>
