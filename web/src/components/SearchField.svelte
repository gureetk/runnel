<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The search field: a pill on surface-3 with the search icon, and a clear
     button once something is typed. The page decides what typing does. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { close, search } from '../lib/icons.ts'

  let {
    value = $bindable(''),
    width = '320px',
    autofocus = false,
    oninput,
    onkeydown,
    input = $bindable(),
  }: {
    value?: string
    width?: string
    autofocus?: boolean
    oninput?: (v: string) => void
    onkeydown?: (e: KeyboardEvent) => void
    input?: HTMLInputElement
  } = $props()

  $effect(() => {
    if (autofocus && input) {
      input.focus()
      const n = input.value.length
      input.setSelectionRange(n, n)
    }
  })
</script>

<label class="search" style:--w={width}>
  <Icon shape={search} size={20} />
  <input
    bind:this={input}
    bind:value
    class="t-body-l"
    type="search"
    placeholder="Search films and shows"
    aria-label="Search films and shows"
    autocomplete="off"
    spellcheck="false"
    data-search
    oninput={() => oninput?.(value)}
    {onkeydown}
  />
  {#if value}
    <button
      class="clear"
      type="button"
      aria-label="Clear the search"
      title="Clear the search"
      onclick={() => {
        value = ''
        oninput?.('')
        input?.focus()
      }}><Icon shape={close} size={20} /></button
    >
  {/if}
</label>

<style>
  .search {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    width: var(--w);
    max-width: 100%;
    height: 40px;
    padding: 0 6px 0 16px;
    border-radius: var(--radius-full);
    background: var(--surface-3);
    color: var(--ink);
    cursor: text;
  }
  .search:focus-within {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  input {
    flex: 1;
    min-width: 0;
    height: 100%;
    border: 0;
    padding: 0;
    background: transparent;
    outline: none;
  }
  input::placeholder {
    color: var(--ink-2);
  }
  input::-webkit-search-cancel-button {
    display: none;
  }
  .clear {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 32px;
    height: 32px;
    border: 0;
    border-radius: 50%;
    padding: 0;
    background: transparent;
    color: var(--ink-2);
    cursor: pointer;
  }
  .clear:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
</style>
