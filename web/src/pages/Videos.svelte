<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A home-videos library, browsed by folder (A3; D49): the path as links,
     the folders in this folder as tiles with how many videos each holds,
     then the videos directly in it as wide cards. Unwatched and the order
     are kept in the address with the folder. -->
<script lang="ts">
  import SparseGrid from '../components/SparseGrid.svelte'
  import ToggleChip from '../components/ToggleChip.svelte'
  import MenuChip from '../components/MenuChip.svelte'
  import Tile from '../components/Tile.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import Button from '../components/Button.svelte'
  import Banner from '../components/Banner.svelte'
  import NotFound from './NotFound.svelte'
  import { api, ApiError, type Card, type Library } from '../lib/api.ts'
  import { crumbs, readVideos, videoSorts, videosQuery, writeVideos, type VideoFilters } from '../lib/browse.ts'
  import { folder as folderIcon } from '../lib/icons.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { tick } from 'svelte'
  import { count, nf } from '../lib/words.ts'

  let { library }: { library: Library } = $props()
  const token = $derived(session.current?.token ?? '')
  const f = $derived(readVideos(here.query))
  const q = $derived(videosQuery(library.id, f))
  const path = $derived(crumbs(f.folder))
  const name = $derived(path.at(-1)?.name ?? library.name)

  let folders = $state<{ name: string; path: string; videos: number }[] | null>(null)
  let total = $state<number | null>(null)
  let first = $state<Card[]>([])
  let failed = $state(false)
  let missing = $state(false)

  // The folders in this folder.
  $effect(() => {
    if (!token) return
    const at = f.folder
    folders = null
    missing = false
    api
      .videoFolders(token, library.id, at)
      .then((r) => at === f.folder && (folders = r.folders))
      .catch((e) => {
        if (e instanceof ApiError && e.status === 404) missing = true
        else failed = true
      })
  })

  // The videos directly in it, whenever the folder or the filters change.
  $effect(() => {
    if (!token) return
    const ask = q
    total = null
    failed = false
    api
      .items(token, { ...ask, limit: 100, offset: 0 })
      .then((r) => {
        if (ask !== q) return
        first = r.items
        total = r.total ?? r.items.length
      })
      .catch((e) => !(e instanceof ApiError && e.status === 404) && (failed = true))
  })

  // Going into a folder, or up, is going to another page: the focus goes to
  // its heading, as App does when the path changes.
  let heading = $state<HTMLElement>()
  let shown: string | null = null
  $effect(() => {
    const at = f.folder
    if (shown !== null && shown !== at) tick().then(() => heading?.focus({ preventScroll: true }))
    shown = at
  })

  function href(change: Partial<VideoFilters>): string {
    return `/library/${library.id}${writeVideos({ ...f, ...change })}`
  }
  function set(change: Partial<VideoFilters>) {
    here.go(href(change), { replace: true })
  }

  const sortText = $derived(f.sort === 'title' ? 'Sort: Title' : f.sort === 'date-asc' ? 'Sort: Date, oldest first' : 'Sort: Date')
</script>

{#if missing}
  <NotFound />
{:else}
  <div class="top">
    <nav aria-label="Folders" class="path t-body-m">
      <ol>
        <li>
          {#if path.length}<a href={href({ folder: '' })}>{library.name}</a>{:else}<span aria-current="page">{library.name}</span>{/if}
        </li>
        {#each path as c, i (c.path)}
          <li>
            <span class="sep" aria-hidden="true">›</span>
            {#if i < path.length - 1}<a href={href({ folder: c.path })}>{c.name}</a>{:else}<span aria-current="page">{c.name}</span>{/if}
          </li>
        {/each}
      </ol>
    </nav>
    <div class="name">
      <h1 class="t-headline" tabindex="-1" bind:this={heading}>{name}</h1>
      {#if total !== null}<span class="t-body-m ink2 tnum">{nf.format(total)}</span>{/if}
    </div>
  </div>

  <div class="chips" role="group" aria-label="Filters">
    <ToggleChip label="Unwatched" on={f.unwatched} onchange={(on) => set({ unwatched: on })} />
    <MenuChip label="Sort" options={videoSorts} value={f.sort} text={sortText} onchange={(v) => set({ sort: v })} />
  </div>

  {#if failed}
    <Banner action="Try again" onaction={() => set({})}>This folder could not be loaded.</Banner>
  {:else}
    {#if folders?.length}
      <section aria-labelledby="folders-h" class="folders">
        <h2 id="folders-h" class="t-title-m">Folders</h2>
        <ul>
          {#each folders as d (d.path)}
            <li><Tile href={href({ folder: d.path })} icon={folderIcon} name={d.name} line={count(d.videos, 'video', 'videos')} /></li>
          {/each}
        </ul>
      </section>
    {/if}
    {#if total === 0 && folders && !folders.length}
      {#if f.unwatched}
        <EmptyState title="Nothing unwatched in {name}" heading="h2">
          {#snippet action()}<Button onclick={() => set({ unwatched: false })}>Show everything</Button>{/snippet}
        </EmptyState>
      {:else}
        <EmptyState title="This library is empty" heading="h2">
          {session.current?.is_admin ? 'Nothing has been found in its folders yet. Libraries shows its folders and its last scan.' : 'Nothing has been found in its folders yet.'}
          {#snippet action()}
            {#if session.current?.is_admin}<Button onclick={() => here.go('/server/libraries')}>Open Libraries</Button>{/if}
          {/snippet}
        </EmptyState>
      {/if}
    {:else if total}
      <section aria-labelledby="videos-h">
        <h2 id="videos-h" class="t-title-m">{f.folder || folders?.length ? `Videos in ${name}` : 'Videos'}</h2>
        {#key q}
          <SparseGrid {total} {first} shape="wide" ctx="folder" label="Videos in {name}" load={(offset, limit) => api.items(token, { ...q, offset, limit })} />
        {/key}
      </section>
    {:else if total === 0 && f.unwatched}
      <p class="t-body-m ink2 none">Nothing unwatched directly in {name}. <a href={href({ unwatched: false })}>Show everything</a></p>
    {/if}
  {/if}
{/if}

<style>
  .top {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    margin-bottom: var(--space-5);
  }
  .path ol {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin: 0;
    padding: 0;
    list-style: none;
    color: var(--ink-2);
  }
  .path li {
    display: inline-flex;
    gap: var(--space-2);
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .path a {
    color: var(--primary);
  }
  .name {
    display: flex;
    align-items: baseline;
    gap: var(--space-3);
    min-width: 0;
  }
  h1 {
    margin: 0;
    outline: none;
    overflow-wrap: anywhere;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-bottom: var(--space-6);
  }
  h2 {
    margin: 0 0 var(--space-4);
  }
  .folders {
    margin-bottom: var(--space-8);
  }
  .folders ul {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .none {
    margin: 0;
  }
  @media (max-width: 599px) {
    .folders li {
      width: 100%;
    }
  }
</style>
