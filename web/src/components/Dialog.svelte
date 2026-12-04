<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A modal dialog over the scrim: a title, what it asks or shows, and its
     actions at the foot, the safe one first. It is the browser's own modal
     dialog, so the page behind it cannot be reached, and Escape closes it.
     The focus goes back where it was when it closes. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let {
    open = $bindable(false),
    title,
    width = 480,
    children,
    actions,
    onclose,
  }: {
    open?: boolean
    title: string
    width?: number
    children: Snippet
    actions?: Snippet
    onclose?: () => void
  } = $props()

  let dialog = $state<HTMLDialogElement>()
  let back: Element | null = null
  const id = `dialog-${Math.random().toString(36).slice(2, 8)}`

  $effect(() => {
    if (!dialog) return
    if (open && !dialog.open) {
      back = document.activeElement
      dialog.showModal()
    } else if (!open && dialog.open) dialog.close()
  })

  function closed() {
    open = false
    onclose?.()
    if (back instanceof HTMLElement && back.isConnected) back.focus()
    back = null
  }
</script>

<dialog bind:this={dialog} class="dialog" style:--w="{width}px" aria-labelledby={open ? id : undefined} onclose={closed}>
  {#if open}
    <h2 class="t-title-l" {id}>{title}</h2>
    <div class="body">{@render children()}</div>
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  {/if}
</dialog>

<style>
  .dialog {
    width: min(var(--w), calc(100vw - 32px));
    max-height: calc(100vh - 32px);
    padding: var(--space-6);
    border: 0;
    border-radius: var(--radius-m);
    background: var(--surface-3);
    color: var(--ink);
    overflow: auto;
  }
  .dialog[open] {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
  }
  .dialog::backdrop {
    background: var(--scrim);
  }
  h2 {
    margin: 0;
  }
  /* A tall body scrolls between the title and the actions, with room for
     focus rings at its edges. */
  .body {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    min-height: 0;
    overflow: auto;
    padding: 4px;
    margin: -4px;
  }
  .actions {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
</style>
