<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Search (docs/18-web-interface.md, section 5, Search): the field, focused
     on arrival; results as they are typed, in the order the server ranks
     them; with nothing typed, the genres to browse by. -->
<script lang="ts">
  import { untrack } from 'svelte'
  import Card from '../components/Card.svelte'
  import SearchField from '../components/SearchField.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { api, type Card as CardT, type Genre } from '../lib/api.ts'
  import { arrows } from '../lib/arrows.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'

  const token = $derived(session.current?.token ?? '')
  let text = $state(here.query.get('q') ?? '')
  let results = $state<CardT[] | null>(null)
  let shown = $state('')
  let genres = $state<Genre[] | null>(null)
  let input = $state<HTMLInputElement>()
  let grid = $state<HTMLElement>()
  let timer: ReturnType<typeof setTimeout> | undefined

  async function find(q: string) {
    const t = q.trim()
    if (!t) {
      results = null
      shown = ''
      return
    }
    try {
      const r = await api.search(token, t, 60)
      if (text.trim() === t) {
        results = r.items
        shown = t
      }
    } catch {
      // The connection's banner says what went wrong.
    }
  }

  function typed(v: string) {
    clearTimeout(timer)
    here.go(v ? `/search?q=${encodeURIComponent(v)}` : '/search', { replace: true })
    timer = setTimeout(() => find(v), 200)
  }

  // An address opened with a query searches at once; Back and Forward
  // search for the query they bring.
  $effect(() => {
    if (token) untrack(() => find(text))
  })
  $effect(() => {
    const q = here.query.get('q') ?? ''
    untrack(() => {
      if (q !== text) {
        text = q
        find(q)
      }
    })
  })

  $effect(() => {
    if (token && genres === null) api.genres(token).then((r) => (genres = r.genres)).catch(() => {})
  })

  function genreHref(g: Genre): string {
    return g.libraries.length === 1 ? `/library/${g.libraries[0]}?genre=${encodeURIComponent(g.name)}` : `/genre/${encodeURIComponent(g.name)}`
  }

  function fieldKeys(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      const c = (grid ?? document.querySelector<HTMLElement>('.genres'))?.querySelector<HTMLElement>('[data-card]')
      if (c) {
        e.preventDefault()
        c.focus()
      }
    }
  }

  function back() {
    input?.focus()
    return true
  }
</script>

<h1 class="visually-hidden" tabindex="-1">Search</h1>
<div class="page">
  <SearchField bind:value={text} bind:input width="640px" autofocus oninput={typed} onkeydown={fieldKeys} />

  {#if text.trim() && results}
    {#if results.length}
      <div class="head">
        <h2 class="t-title-m">Results</h2>
        <span class="t-body-m ink2 tnum" aria-live="polite">{results.length}</span>
      </div>
      <ul class="grid" bind:this={grid} aria-label="Results" use:arrows={{ grid: true, edge: back }}>
        {#each results as c (c.id)}
          <li><Card card={c} ctx="search" /></li>
        {/each}
      </ul>
      <p class="t-body-m ink2">Matches any part of a title, its original title and its other titles. Up and down move between the field and the results.</p>
    {:else}
      <EmptyState title="Nothing matches “{shown}”" heading="h2">Try fewer letters, or another part of the title.</EmptyState>
    {/if}
  {:else if !text.trim() && genres && genres.length}
    <h2 class="t-title-m">Browse by genre</h2>
    <ul class="genres" aria-label="Genres" use:arrows={{ grid: true, edge: back }}>
      {#each genres as g (g.name)}
        <li>
          <a class="genre" href={genreHref(g)} data-card>
            <span class="t-title-s">{g.name}</span>
            <span class="t-body-m ink2 tnum">{g.items.toLocaleString('en')}</span>
          </a>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 28px;
  }
  .head {
    display: flex;
    align-items: baseline;
    gap: var(--space-3);
    margin-bottom: -12px;
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 28px 20px;
  }
  .genres {
    list-style: none;
    margin: -12px 0 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: var(--space-4);
    max-width: 1000px;
  }
  .genre {
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: 2px;
    height: 72px;
    padding: 0 20px;
    border-radius: var(--radius-m);
    background: var(--surface-1);
    color: var(--ink);
    text-decoration: none;
  }
  .genre:hover {
    background: var(--surface-2);
  }
  @media (max-width: 899px) {
    .genres {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 599px) {
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 10px;
    }
  }
</style>
