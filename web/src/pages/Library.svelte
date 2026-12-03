<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A library: its name and count, filters, and every item as a grid, with
     the letter column while it is sorted by title (docs/18-web-interface.md,
     section 5, A library). A mixed library has films and series together,
     with a chip group to keep to one (A2). A home-videos library is browsed
     by folder instead (pages/Videos.svelte). -->
<script lang="ts">
  import NotFound from './NotFound.svelte'
  import Videos from './Videos.svelte'
  import SparseGrid from '../components/SparseGrid.svelte'
  import AlphaJump from '../components/AlphaJump.svelte'
  import ChoiceChips from '../components/ChoiceChips.svelte'
  import ToggleChip from '../components/ToggleChip.svelte'
  import MenuChip from '../components/MenuChip.svelte'
  import SearchField from '../components/SearchField.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import Button from '../components/Button.svelte'
  import Banner from '../components/Banner.svelte'
  import { api, type Card, type Letters } from '../lib/api.ts'
  import { filtered, query, read, sortText, sorts, write, type Filters } from '../lib/browse.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { count, libraryCount } from '../lib/words.ts'

  let { id }: { id: number } = $props()
  const library = $derived(libraries.list.find((l) => l.id === id))
  const token = $derived(session.current?.token ?? '')
  const f = $derived<Filters>(library ? read(here.query, library.kind) : read(new URLSearchParams(), 'movies'))
  const q = $derived(query(id, f))
  const byTitle = $derived(f.sort === 'title')

  let total = $state<number | null>(null)
  let first = $state<Card[]>([])
  let failed = $state(false)
  let letters = $state<Letters | null>(null)
  let genres = $state<{ value: string; label: string }[]>([{ value: '', label: 'All genres' }])
  let split = $state<{ films: number; series: number } | null>(null)
  let firstSeen = $state(0)
  let grid = $state<SparseGrid>()

  // The first page of the list, whenever the library or its filters change.
  $effect(() => {
    if (!library || !token || library.kind === 'videos') return
    const ask = q
    total = null
    letters = null
    failed = false
    api
      .items(token, { ...ask, limit: 100, offset: 0 })
      .then((r) => {
        if (ask !== q) return
        first = r.items
        total = r.total ?? r.items.length
      })
      .catch(() => (failed = true))
    if (byTitle) {
      api
        .letters(token, { library: id, type: ask.type, genre: ask.genre, played: ask.played })
        .then((r) => ask === q && (letters = r))
        .catch(() => {})
    }
  })

  // The genres of this library, and for a mixed one how many of each kind.
  $effect(() => {
    if (!library || !token || library.kind === 'videos') return
    api
      .genres(token, id)
      .then((r) => (genres = [{ value: '', label: 'All genres' }, ...r.genres.map((g) => ({ value: g.name, label: g.name }))]))
      .catch(() => {})
    if (library.kind === 'mixed') {
      Promise.all([api.items(token, { library: id, type: 'movie', limit: 1 }), api.items(token, { library: id, type: 'series', limit: 1 })])
        .then(([a, b]) => (split = { films: a.total ?? 0, series: b.total ?? 0 }))
        .catch(() => {})
    }
  })

  function set(change: Partial<Filters>) {
    here.go(`/library/${id}${write({ ...f, ...change })}`, { replace: true })
  }

  const current = $derived.by(() => {
    if (!letters) return null
    let at: string | null = null
    for (const l of letters.letters) if (l.offset <= firstSeen) at = l.letter
    return at
  })

  const heading = $derived(
    library?.kind === 'mixed' && split
      ? `${count(split.films, 'film', 'films')} · ${count(split.series, 'series', 'series')}`
      : library
        ? libraryCount(library).replace(/ .*/, '')
        : '',
  )
  const nothing = $derived(f.unwatched && !f.genre && !f.type ? `Nothing unwatched in ${library?.name}` : `Nothing in ${library?.name} matches these filters`)
</script>

{#if library?.kind === 'videos'}
  <Videos {library} />
{:else if library}
  <div class="top">
    <div class="name">
      <h1 class="t-headline" tabindex="-1">{library.name}</h1>
      <span class="t-body-m ink2 tnum">{heading}</span>
    </div>
    <div class="find"><SearchField oninput={(v) => v && here.go(`/search?q=${encodeURIComponent(v)}`)} /></div>
  </div>

  <div class="chips" role="group" aria-label="Filters">
    {#if library.kind === 'mixed'}
      <ChoiceChips
        label="What to show"
        options={[
          { value: '', label: 'All' },
          { value: 'movie', label: 'Films' },
          { value: 'series', label: 'Series' },
        ]}
        value={f.type}
        onchange={(v) => set({ type: v as Filters['type'] })}
      />
    {/if}
    <ToggleChip label="Unwatched" on={f.unwatched} onchange={(on) => set({ unwatched: on })} />
    {#if genres.length > 1}
      <MenuChip label="Genre" options={genres} value={f.genre} text={f.genre || 'Genre'} onchange={(v) => set({ genre: v })} />
    {/if}
    <MenuChip label="Sort" options={sorts} value={f.sort} text={sortText(f.sort)} onchange={(v) => set({ sort: v })} />
  </div>

  {#if failed}
    <Banner action="Try again" onaction={() => set({})}>The library could not be loaded.</Banner>
  {:else if total === 0 && !filtered(f)}
    <EmptyState title="This library is empty" heading="h2">
      {session.current?.is_admin ? 'Nothing has been found in its folders yet. Libraries shows its folders and its last scan.' : 'Nothing has been found in its folders yet.'}
      {#snippet action()}
        {#if session.current?.is_admin}<Button onclick={() => here.go('/server/libraries')}>Open Libraries</Button>{/if}
      {/snippet}
    </EmptyState>
  {:else if total === 0}
    <EmptyState title={nothing} heading="h2">
      {#snippet action()}<Button onclick={() => here.go(`/library/${id}`, { replace: true })}>Show everything</Button>{/snippet}
    </EmptyState>
  {:else if total !== null}
    <div class="body">
      {#key q}
        <SparseGrid
          bind:this={grid}
          bind:onfirst={firstSeen}
          {total}
          {first}
          ctx={library.kind === 'mixed' && !f.type ? 'mixed' : 'grid'}
          label={library.name}
          load={(offset, limit) => api.items(token, { ...q, offset, limit })}
        />
      {/key}
      {#if byTitle && letters && letters.letters.length > 1}
        <AlphaJump letters={letters.letters} {current} onjump={(o) => grid?.scrollTo(o)} />
      {/if}
    </div>
  {/if}
{:else if libraries.loaded}
  <NotFound />
{/if}

<style>
  .top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
    margin-bottom: var(--space-5);
  }
  .name {
    display: flex;
    align-items: baseline;
    gap: var(--space-3);
    min-width: 0;
  }
  h1 {
    outline: none;
    overflow-wrap: anywhere;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-bottom: var(--space-6);
  }
  .body {
    display: flex;
    gap: var(--space-4);
    align-items: flex-start;
  }
  @media (max-width: 599px) {
    .find {
      display: none;
    }
    .chips {
      flex-wrap: nowrap;
      overflow-x: auto;
      margin: 0 calc(-1 * var(--space-4)) var(--space-4);
      padding: 4px var(--space-4);
      scrollbar-width: none;
    }
    .chips :global(.chips) {
      flex-wrap: nowrap;
    }
    .body {
      gap: 6px;
    }
  }
</style>
