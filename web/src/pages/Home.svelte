<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Home. So far its last row, the libraries; its other rows come with the
     pages that browse (docs/18-web-interface.md). -->
<script lang="ts">
  import LibraryTile from '../components/LibraryTile.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { session } from '../lib/session.svelte.ts'
</script>

<h1 class="t-headline" tabindex="-1">Home</h1>

{#if libraries.loaded && libraries.list.length === 0}
  <EmptyState title="There are no libraries yet" heading="h2">
    {session.current?.is_admin ? 'Add a folder of films or shows as a library.' : 'An admin adds them.'}
  </EmptyState>
{:else if libraries.list.length}
  <section aria-labelledby="libraries">
    <h2 class="t-title-m" id="libraries">Libraries</h2>
    <ul class="tiles">
      {#each libraries.list as l (l.id)}<li><LibraryTile library={l} /></li>{/each}
    </ul>
  </section>
{/if}

<style>
  h1 {
    margin-bottom: var(--space-8);
    outline: none;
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
</style>
