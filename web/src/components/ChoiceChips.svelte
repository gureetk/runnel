<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One choice of a few, as filter chips: the chosen one filled, with a
     check. A radio group to the keyboard: Tab reaches the chosen chip, the
     arrows move and choose. -->
<script lang="ts" generics="V extends string">
  import Icon from './Icon.svelte'
  import { check } from '../lib/icons.ts'

  let {
    label,
    options,
    value = $bindable(),
    onchange,
  }: {
    label: string
    options: readonly { value: V; label: string; disabled?: boolean }[]
    value: V
    onchange?: (value: V, before: V) => void
  } = $props()

  let group = $state<HTMLElement>()

  function choose(v: V) {
    if (v === value) return
    const before = value
    value = v
    onchange?.(v, before)
  }

  function key(e: KeyboardEvent) {
    const open = options.filter((o) => !o.disabled)
    const i = open.findIndex((o) => o.value === value)
    let next = -1
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = (i + 1) % open.length
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = (i - 1 + open.length) % open.length
    else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = open.length - 1
    if (next < 0) return
    e.preventDefault()
    choose(open[next].value)
    group?.querySelectorAll<HTMLElement>('[role="radio"]')[options.indexOf(open[next])]?.focus()
  }
</script>

<div class="chips" role="radiogroup" aria-label={label} bind:this={group}>
  {#each options as o (o.value)}
    <button
      class="chip"
      class:on={o.value === value}
      type="button"
      role="radio"
      aria-checked={o.value === value}
      tabindex={o.value === value ? 0 : -1}
      disabled={o.disabled}
      onclick={() => choose(o.value)}
      onkeydown={key}
    >
      {#if o.value === value}<Icon shape={check} size={18} />{/if}
      <span>{o.label}</span>
    </button>
  {/each}
</div>

<style>
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .chip {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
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
  .chip > :global(*) {
    position: relative;
  }
  .chip::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .chip:hover:not(:disabled)::before {
    opacity: var(--state-hover);
  }
  .chip:active:not(:disabled)::before {
    opacity: var(--state-pressed);
  }
  .chip.on {
    background: var(--primary-c);
    border-color: transparent;
    color: var(--on-primary-c);
    padding-left: 8px;
  }
  .chip:disabled {
    opacity: var(--state-disabled);
    cursor: default;
  }
</style>
