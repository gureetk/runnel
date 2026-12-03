<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A section of a settings page: a heading over a surface-1 block of rows,
     and a note under it. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let { title, note, children }: { title: string; note?: string; children: Snippet } = $props()
  const id = $props.id()
</script>

<section class="section" aria-labelledby="{id}-h">
  <h2 class="t-title-m" id="{id}-h">{title}</h2>
  <div class="block">{@render children()}</div>
  {#if note}<p class="t-body-m note">{note}</p>{/if}
</section>

<style>
  .section {
    display: flex;
    flex-direction: column;
    margin-bottom: 28px;
  }
  h2 {
    margin: 0 0 var(--space-2);
  }
  .block {
    display: flex;
    flex-direction: column;
    padding: var(--space-1);
    border-radius: var(--radius-m);
    background: var(--surface-1);
  }
  .note {
    margin: var(--space-2) var(--space-4) 0;
    color: var(--ink-2);
  }
</style>
