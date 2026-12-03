<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- My list, /my-list: what the person has put on it, newest first or by
     title, all of it or one kind, unavailable items included
     (docs/18-web-interface.md, section 5, My list). -->
<script lang="ts">
  import SparseGrid from '../components/SparseGrid.svelte'
  import ChoiceChips from '../components/ChoiceChips.svelte'
  import MenuChip from '../components/MenuChip.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import Button from '../components/Button.svelte'
  import Banner from '../components/Banner.svelte'
  import { api, type Card } from '../lib/api.ts'
  import { listQuery, listSorts, readList, writeList, type ListFilters } from '../lib/browse.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { nf } from '../lib/words.ts'

  const token = $derived(session.current?.token ?? '')
  const f = $derived(readList(here.query))
  const q = $derived(listQuery(f))
  const videos = $derived(libraries.list.some((l) => l.kind === 'videos'))

  let total = $state<number | null>(null)
  let first = $state<Card[]>([])
  let failed = $state(false)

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
      .catch(() => (failed = true))
  })

  function set(change: Partial<ListFilters>) {
    here.go(`/my-list${writeList({ ...f, ...change })}`, { replace: true })
  }

  const kinds = $derived([
    { value: '', label: 'All' },
    { value: 'movie', label: 'Films' },
    { value: 'series', label: 'Shows' },
    ...(videos || f.type === 'video' ? [{ value: 'video', label: 'Home videos' }] : []),
  ])
  const what: Record<string, string> = { movie: 'films', series: 'shows', video: 'home videos' }
</script>

<div class="top">
  <h1 class="t-headline" tabindex="-1">My list</h1>
  {#if total !== null}<span class="t-body-m ink2 tnum">{nf.format(total)}</span>{/if}
</div>

<div class="chips" role="group" aria-label="Filters">
  <ChoiceChips label="What to show" options={kinds} value={f.type} onchange={(v) => set({ type: v as ListFilters['type'] })} />
  <MenuChip
    label="Sort"
    options={listSorts}
    value={f.sort}
    text={f.sort === 'title' ? 'Sort: Title' : 'Sort: Date added'}
    onchange={(v) => set({ sort: v })}
  />
</div>

{#if failed}
  <Banner action="Try again" onaction={() => set({})}>My list could not be loaded.</Banner>
{:else if total === 0 && !f.type}
  <EmptyState title="Nothing on your list yet" heading="h2">Add films, shows and home videos with the My list button on their pages, or from a card's menu.</EmptyState>
{:else if total === 0}
  <EmptyState title="No {what[f.type]} on your list" heading="h2">
    {#snippet action()}<Button onclick={() => set({ type: '' })}>Show everything</Button>{/snippet}
  </EmptyState>
{:else if total !== null}
  {#key q}
    <SparseGrid {total} {first} ctx={f.type ? 'grid' : 'mixed'} label="My list" load={(offset, limit) => api.items(token, { ...q, offset, limit })} />
  {/key}
{/if}

<style>
  .top {
    display: flex;
    align-items: baseline;
    gap: 12px;
    min-height: 40px;
  }
  h1 {
    margin: 0;
    outline: none;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin: var(--space-5) 0 var(--space-6);
  }
  @media (max-width: 599px) {
    .chips {
      flex-wrap: nowrap;
      overflow-x: auto;
      scrollbar-width: none;
      margin-left: -16px;
      margin-right: -16px;
      padding: 0 16px;
    }
  }
</style>
