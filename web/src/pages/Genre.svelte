<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A genre held by several libraries: a row of its titles for each, each
     row's "See all" opening that library with the genre chosen. -->
<script lang="ts">
  import Row from '../components/Row.svelte'
  import Card from '../components/Card.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { api, type Card as CardT } from '../lib/api.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { session } from '../lib/session.svelte.ts'

  let { name }: { name: string } = $props()
  const token = $derived(session.current?.token ?? '')
  let rows = $state<{ id: number; name: string; items: CardT[] }[] | null>(null)

  $effect(() => {
    if (!token || !libraries.loaded) return
    const list = libraries.list
    api
      .genres(token)
      .then(async (r) => {
        const g = r.genres.find((x) => x.name === name)
        if (!g) return (rows = [])
        const out = await Promise.all(
          g.libraries.map(async (id) => {
            const l = list.find((x) => x.id === id)
            const page = await api.items(token, { library: id, genre: name, limit: 20 })
            return { id, name: l?.name ?? '', items: page.items }
          }),
        )
        rows = out.filter((x) => x.items.length)
      })
      .catch(() => {})
  })
</script>

<h1 class="t-headline" tabindex="-1">{name}</h1>
{#if rows && !rows.length}
  <EmptyState title="Nothing in this genre" heading="h2">No library holds a title of this genre.</EmptyState>
{:else if rows}
  <div class="rows">
    {#each rows as r (r.id)}
      <Row title={r.name} id="genre-{r.id}" all="/library/{r.id}?genre={encodeURIComponent(name)}">
        {#each r.items as c (c.id)}<li style:width="150px"><Card card={c} /></li>{/each}
      </Row>
    {/each}
  </div>
{/if}

<style>
  h1 {
    margin-bottom: var(--space-8);
    outline: none;
  }
  .rows {
    display: flex;
    flex-direction: column;
    gap: 36px;
  }
</style>
