<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Every library, as Home's tiles: where the navigation's Libraries item leads
     when the libraries do not fit in it by name. -->
<script lang="ts">
  import LibraryTile from '../components/LibraryTile.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { libraries } from '../lib/libraries.svelte.ts'
</script>

<h1 class="t-headline" tabindex="-1">Libraries</h1>
{#if libraries.loaded && !libraries.list.length}
  <EmptyState title="There are no libraries yet" heading="h2" />
{:else}
  <ul class="tiles">
    {#each libraries.list as l (l.id)}<li><LibraryTile library={l} /></li>{/each}
  </ul>
{/if}

<style>
  h1 {
    margin-bottom: var(--space-8);
    outline: none;
  }
  .tiles {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
  }
</style>
