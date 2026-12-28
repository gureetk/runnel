<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Home (docs/18-web-interface.md, section 5, Home): the hero row drawn
     from Recently added, then Continue watching, Next up, Recently added,
     My list, and the libraries. A row with nothing in it is left out. -->
<script lang="ts">
  import LibraryTile from '../components/LibraryTile.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import HeroCard from '../components/HeroCard.svelte'
  import Card from '../components/Card.svelte'
  import Row from '../components/Row.svelte'
  import SearchField from '../components/SearchField.svelte'
  import { api, type HomeRows } from '../lib/api.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'

  const token = $derived(session.current?.token ?? '')
  let home = $state<HomeRows | null>(null)

  function load() {
    if (!token) return
    const t = token
    api
      .home(t)
      .then((h) => t === token && (home = h))
      .catch(() => {})
  }

  $effect(load)

  $effect(() => {
    const again = () => document.visibilityState === 'visible' && load()
    document.addEventListener('visibilitychange', again)
    return () => document.removeEventListener('visibilitychange', again)
  })

  const hero = $derived(home?.recent.slice(0, 3) ?? [])
</script>

<div class="top">
  <h1 class="t-headline" tabindex="-1">Home</h1>
  <div class="find"><SearchField oninput={(v) => v && here.go(`/search?q=${encodeURIComponent(v)}`)} /></div>
</div>

{#if libraries.loaded && libraries.list.length === 0}
  {#if session.current?.is_admin}
    <EmptyState title="There are no libraries yet" heading="h2">Add a folder of films or shows as a library.</EmptyState>
  {:else}
    <EmptyState title="No libraries have been shared with you yet" heading="h2">Ask an admin to share one with you.</EmptyState>
  {/if}
{:else}
  <div class="rows">
    {#if hero.length}
      <ul class="hero" aria-label="New">
        {#each hero as c, i (c.id)}<li><HeroCard card={c} eager={i < 2} /></li>{/each}
      </ul>
    {/if}
    {#if home?.continue.length}
      <Row title="Continue watching" id="row-continue" all="/home/continue">
        {#each home.continue as c (c.id)}<li class="wide"><Card card={c} shape="wide" ctx="continue" /></li>{/each}
      </Row>
    {/if}
    {#if home?.next_up.length}
      <Row title="Next up" id="row-next" all="/home/next-up">
        {#each home.next_up as c (c.id)}<li class="wide"><Card card={c} shape="wide" ctx="next" /></li>{/each}
      </Row>
    {/if}
    {#if home?.recent.length}
      <Row title="Recently added" id="row-recent" all="/home/recent">
        {#each home.recent as c (c.id)}<li class="poster"><Card card={c} ctx="recent" /></li>{/each}
      </Row>
    {/if}
    {#if home?.list.length}
      <Row title="My list" id="row-list" all="/my-list">
        {#each home.list as c (c.id)}<li class="poster"><Card card={c} /></li>{/each}
      </Row>
    {/if}
    {#if libraries.list.length}
      <section aria-labelledby="libraries">
        <h2 class="t-title-m" id="libraries">Libraries</h2>
        <ul class="tiles">
          {#each libraries.list as l (l.id)}<li><LibraryTile library={l} /></li>{/each}
        </ul>
      </section>
    {/if}
  </div>
{/if}

<style>
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
    min-height: 40px;
    margin-bottom: 36px;
  }
  h1 {
    outline: none;
  }
  .rows {
    display: flex;
    flex-direction: column;
    gap: 36px;
  }
  .hero {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 20px;
  }
  .hero li:nth-child(3) {
    display: none;
  }
  @media (min-width: 1600px) {
    .hero {
      grid-template-columns: repeat(3, minmax(0, 1fr));
    }
    .hero li:nth-child(3) {
      display: block;
    }
  }
  .wide {
    width: 300px;
  }
  .poster {
    width: 150px;
  }
  h2 {
    margin-bottom: var(--space-3);
  }
  .tiles {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
  }
  @media (max-width: 599px) {
    .top {
      margin-bottom: var(--space-4);
    }
    .find {
      display: none;
    }
    .rows {
      gap: var(--space-6);
    }
    .hero {
      display: flex;
      overflow-x: auto;
      scroll-snap-type: x mandatory;
      scrollbar-width: none;
      gap: var(--space-3);
    }
    .hero li,
    .hero li:nth-child(3) {
      display: block;
      flex: none;
      width: 100%;
      scroll-snap-align: start;
    }
    .wide {
      width: 240px;
    }
    .poster {
      width: 110px;
    }
  }
</style>
