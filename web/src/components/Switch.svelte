<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A setting that is on or off: its label, a line under it, and the switch
     at the end of the row. The whole row turns it. With flush the row has
     no room at its sides, to line up with rows around it that have none. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let {
    label,
    on = $bindable(false),
    disabled = false,
    flush = false,
    children,
  }: { label: string; on?: boolean; disabled?: boolean; flush?: boolean; children?: Snippet } = $props()

  const id = $props.id()
</script>

<button
  class="row"
  class:flush
  type="button"
  role="switch"
  aria-checked={on}
  aria-labelledby="{id}-label"
  aria-describedby={children ? `${id}-line` : undefined}
  {disabled}
  onclick={() => (on = !on)}
>
  <span class="text">
    <span class="t-body-l" id="{id}-label">{label}</span>
    {#if children}<span class="t-body-m ink2" id="{id}-line">{@render children()}</span>{/if}
  </span>
  <span class="switch" class:on aria-hidden="true"><i></i></span>
</button>

<style>
  .row {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    width: 100%;
    min-height: 64px;
    padding: var(--space-2) var(--space-4);
    border: 0;
    border-radius: var(--radius-s);
    background: transparent;
    color: var(--ink);
    text-align: left;
    cursor: pointer;
  }
  .row.flush {
    padding-left: 0;
    padding-right: 0;
  }
  .row::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .row:hover:not(:disabled)::before {
    opacity: var(--state-hover);
  }
  .row:disabled {
    opacity: var(--state-disabled);
    cursor: default;
  }
  .text {
    position: relative;
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .switch {
    position: relative;
    flex: none;
    width: 44px;
    height: 24px;
    border-radius: var(--radius-full);
    background: var(--surface-4);
    border: 2px solid var(--outline);
    transition: background var(--dur-short);
  }
  .switch i {
    position: absolute;
    top: 4px;
    left: 4px;
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: var(--outline);
    transition:
      left var(--dur-short),
      width var(--dur-short),
      height var(--dur-short),
      top var(--dur-short);
  }
  .switch.on {
    background: var(--primary);
    border-color: var(--primary);
  }
  .switch.on i {
    left: 20px;
    top: 1px;
    width: 18px;
    height: 18px;
    background: var(--on-primary);
  }
</style>
