<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A library: its name and what it holds. Its grid comes with the pages that
     browse (docs/18-web-interface.md). -->
<script lang="ts">
  import NotFound from './NotFound.svelte'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { libraryCount } from '../lib/words.ts'

  let { id }: { id: number } = $props()
  const library = $derived(libraries.list.find((l) => l.id === id))
</script>

{#if library}
  <h1 class="t-headline" tabindex="-1">{library.name}</h1>
  <p class="t-body-l ink2">{libraryCount(library)}</p>
{:else if libraries.loaded}
  <NotFound />
{/if}

<style>
  h1 {
    outline: none;
    overflow-wrap: anywhere;
  }
</style>
