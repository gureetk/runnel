<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The audio or the subtitle choice: a menu over the controls, one row for
     each track, the current one ticked. The arrows move, Enter chooses,
     Escape closes and gives the focus back. -->
<script lang="ts" module>
  export interface Choice {
    key: string
    label: string
    on: boolean
    pick: () => void
  }
</script>

<script lang="ts">
  import { tick } from 'svelte'
  import Icon from '../../components/Icon.svelte'
  import { check } from '../../lib/icons.ts'

  let {
    title,
    choices,
    note = '',
    more,
    onclose,
  }: { title: string; choices: Choice[]; note?: string; more?: { label: string; run: () => void }; onclose: () => void } = $props()

  let menu = $state<HTMLDivElement>()

  $effect(() => {
    tick().then(() => (menu?.querySelector<HTMLElement>('[aria-checked="true"]') ?? menu?.querySelector<HTMLElement>('button'))?.focus())
  })

  function keys(e: KeyboardEvent) {
    const list = menu ? [...menu.querySelectorAll<HTMLButtonElement>('button')] : []
    const i = list.indexOf(document.activeElement as HTMLButtonElement)
    let n = -1
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      return onclose()
    }
    if (e.key === 'ArrowDown') n = (i + 1) % list.length
    else if (e.key === 'ArrowUp') n = (i - 1 + list.length) % list.length
    else if (e.key === 'Home') n = 0
    else if (e.key === 'End') n = list.length - 1
    else return
    e.preventDefault()
    e.stopPropagation()
    list[n]?.focus()
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="panel" bind:this={menu} onkeydown={keys}>
  <p class="t-title-s head" id="track-menu">{title}</p>
  <div role="menu" aria-labelledby="track-menu">
    {#each choices as c (c.key)}
      <button type="button" role="menuitemradio" aria-checked={c.on} class="row t-body-l" onclick={c.pick}>
        <span class="tick">{#if c.on}<Icon shape={check} size={20} />{/if}</span>
        <span>{c.label}</span>
      </button>
    {/each}
    {#if more}
      <button type="button" role="menuitem" class="row t-body-l more" onclick={more.run}><span class="tick"></span><span>{more.label}</span></button>
    {/if}
  </div>
  {#if note}<p class="t-body-m ink2 note">{note}</p>{/if}
</div>

<style>
  .panel {
    position: absolute;
    right: 16px;
    bottom: 100%;
    width: min(360px, calc(100vw - 32px));
    max-height: min(420px, 60vh);
    overflow-y: auto;
    padding: 8px;
    margin-bottom: 8px;
    border-radius: var(--radius-m);
    border: 1px solid var(--outline-2);
    background: var(--surface-1);
    color: var(--ink);
  }
  .head {
    padding: 6px 12px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    width: 100%;
    min-height: 44px;
    padding: 6px 12px;
    border: 0;
    border-radius: var(--radius-s);
    background: transparent;
    color: var(--ink);
    text-align: left;
    cursor: pointer;
  }
  .row:hover,
  .row:focus-visible {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .row:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .tick {
    width: 20px;
    flex: none;
  }
  .more {
    border-top: 1px solid var(--outline-2);
    border-radius: 0 0 var(--radius-s) var(--radius-s);
  }
  .note {
    padding: 6px 12px 4px;
  }
</style>
