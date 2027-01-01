<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A row of a settings block that shows a value: its label, a line under it,
     and at its end the value or a button. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let { label, line, trail, children }: { label: string; line?: string; trail?: Snippet; children?: Snippet } = $props()
</script>

<div class="row" class:two={!!line || !!children}>
  <span class="text">
    <span class="t-body-l">{label}</span>
    {#if children}<span class="t-body-m ink2">{@render children()}</span>{:else if line}<span class="t-body-m ink2">{line}</span>{/if}
  </span>
  {#if trail}<span class="trail t-body-m">{@render trail()}</span>{/if}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 48px;
    padding: var(--space-2) var(--space-4);
    color: var(--ink);
  }
  .row.two {
    min-height: 64px;
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    overflow-wrap: anywhere;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .trail {
    flex: none;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-2);
    max-width: 50%;
    color: var(--ink-2);
    text-align: right;
    overflow-wrap: anywhere;
  }
</style>
