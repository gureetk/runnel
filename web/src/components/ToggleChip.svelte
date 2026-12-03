<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A filter chip that is on or off, such as Unwatched: filled with a check
     while on. A toggle button to screen readers. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { check } from '../lib/icons.ts'

  let { label, on, onchange }: { label: string; on: boolean; onchange: (on: boolean) => void } = $props()
</script>

<button class="chip" class:on type="button" aria-pressed={on} onclick={() => onchange(!on)}>
  {#if on}<Icon shape={check} size={18} />{/if}
  <span>{label}</span>
</button>

<style>
  .chip {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    flex: none;
    height: 32px;
    padding: 0 16px;
    border: var(--hairline) solid var(--outline);
    border-radius: var(--radius-s);
    background: transparent;
    color: var(--ink);
    font-size: 14px;
    line-height: 20px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
  }
  .chip::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
  }
  .chip:hover::before {
    opacity: var(--state-hover);
  }
  .on {
    padding-left: 8px;
    background: var(--primary-c);
    border-color: transparent;
    color: var(--on-primary-c);
  }
</style>
