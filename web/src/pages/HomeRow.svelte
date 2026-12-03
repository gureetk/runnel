<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One of Home's rows in full, as its "See all" opens it: Continue
     watching, Next up or Recently added, as a grid. -->
<script lang="ts">
  import Card from '../components/Card.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { api, type Card as CardT, type HomeRows } from '../lib/api.ts'
  import { arrows } from '../lib/arrows.ts'
  import { session } from '../lib/session.svelte.ts'
  import type { HomeRowName } from '../lib/router.ts'

  const rows = {
    continue: { title: 'Continue watching', key: 'continue', ctx: 'continue', shape: 'wide' },
    'next-up': { title: 'Next up', key: 'next_up', ctx: 'next', shape: 'wide' },
    recent: { title: 'Recently added', key: 'recent', ctx: 'recent', shape: 'poster' },
  } as const

  let { row }: { row: HomeRowName } = $props()
  const r = $derived(rows[row])
  const token = $derived(session.current?.token ?? '')
  let items = $state<CardT[] | null>(null)

  $effect(() => {
    if (!token) return
    const key = r.key as keyof HomeRows
    api
      .home(token, { limit: 200 })
      .then((h) => (items = h[key]))
      .catch(() => {})
  })
</script>

<h1 class="t-headline" tabindex="-1">{r.title}</h1>
{#if items && !items.length}
  <EmptyState title="Nothing here now" heading="h2">This row of Home is empty.</EmptyState>
{:else if items}
  <ul class="grid {r.shape}" aria-label={r.title} use:arrows={{ grid: true }}>
    {#each items as c (c.id)}<li><Card card={c} shape={r.shape} ctx={r.ctx} /></li>{/each}
  </ul>
{/if}

<style>
  h1 {
    margin-bottom: var(--space-8);
    outline: none;
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 28px 20px;
  }
  .grid.wide {
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  }
  @media (max-width: 599px) {
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 10px;
    }
    .grid.wide {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
