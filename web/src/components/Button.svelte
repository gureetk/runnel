<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A pill button: primary for a page's one main action, tonal for the rest,
     text for low emphasis, danger for what cannot be undone. Busy shows a
     ring and says what is happening. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let {
    variant = 'tonal',
    type = 'button',
    block = false,
    busy = false,
    disabled = false,
    form,
    expanded,
    controls,
    onclick,
    children,
  }: {
    variant?: 'primary' | 'tonal' | 'text' | 'danger'
    type?: 'button' | 'submit'
    block?: boolean
    busy?: boolean
    disabled?: boolean
    // The form it submits, when it is outside it, as a dialog's actions are.
    form?: string
    expanded?: boolean
    controls?: string
    onclick?: (e: MouseEvent) => void
    children: Snippet
  } = $props()
</script>

<button
  class="btn {variant}"
  class:block
  {type}
  {form}
  disabled={disabled || busy}
  aria-busy={busy}
  aria-expanded={expanded}
  aria-controls={controls}
  {onclick}
>
  {#if busy}<span class="spin" aria-hidden="true"></span>{/if}
  <span>{@render children()}</span>
</button>

<style>
  .btn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    height: var(--btn-h-web);
    padding: 0 20px;
    border: 0;
    border-radius: var(--radius-full);
    font-size: 15px;
    line-height: 20px;
    font-weight: 600;
    letter-spacing: 0.01em;
    white-space: nowrap;
    cursor: pointer;
    background: var(--surface-3);
    color: var(--ink);
  }
  .btn > * {
    position: relative;
  }
  .btn > span {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  .btn::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .btn:hover:not(:disabled)::before {
    opacity: var(--state-hover);
  }
  .btn:active:not(:disabled)::before {
    opacity: var(--state-pressed);
  }
  .primary {
    background: var(--primary);
    color: var(--on-primary);
  }
  .text {
    background: transparent;
    color: var(--primary);
    padding: 0 12px;
  }
  .danger {
    background: var(--error-c);
    color: var(--on-error-c);
  }
  .block {
    display: flex;
    width: 100%;
  }
  .btn:disabled {
    background: transparent;
    color: var(--ink);
    cursor: default;
  }
  .btn:disabled::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: var(--ink);
    opacity: var(--state-disabled-c);
  }
  .btn:disabled > * {
    opacity: var(--state-disabled);
  }
  .text:disabled::after {
    display: none;
  }
  .spin {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    border: 2px solid currentColor;
    border-right-color: transparent;
    flex: none;
    animation: spin 0.8s linear infinite;
  }
</style>
