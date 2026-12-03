<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The facts of a file as small chips, which are one button that opens
     File details (DS5). Until the facts are in, the row keeps its height
     and is empty, so that nothing below it moves. -->
<script lang="ts">
  let { chips, onopen }: { chips: string[] | null; onopen: () => void } = $props()
</script>

{#if chips?.length}
  <button class="row" type="button" aria-label="File details: {chips.join(', ')}" onclick={onopen}>
    {#each chips as c (c)}<span class="chip t-label-m">{c}</span>{/each}
  </button>
{:else}
  <div class="row empty" aria-hidden="true"></div>
{/if}

<style>
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-self: flex-start;
    min-height: 24px;
    padding: 0;
    border: 0;
    border-radius: var(--radius-xs);
    background: none;
    color: inherit;
    font: inherit;
    cursor: pointer;
  }
  .row:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: 4px;
  }
  .empty {
    cursor: default;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    background: var(--surface-3);
    color: var(--ink);
    white-space: nowrap;
  }
  .row:hover .chip {
    background: var(--surface-4);
  }
</style>
