<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A menu of actions, at a point on the screen: a card's menu, or an
     episode's More. With the keyboard: it opens on its first item; the
     arrows, Home and End move; Enter chooses; Escape and Tab close it, and
     the focus goes back to what opened it. -->
<script lang="ts" module>
  export interface MenuItem {
    label: string
    run: () => void
    disabled?: boolean
  }
</script>

<script lang="ts">
  import { tick } from 'svelte'

  let {
    items,
    x,
    y,
    label,
    back,
    onclose,
  }: { items: MenuItem[]; x: number; y: number; label: string; back?: HTMLElement | null; onclose: () => void } = $props()

  let menu = $state<HTMLUListElement>()
  // A scroll of the page closes the menu, but not the small one that can
  // come with the press that opened it.
  const scrolledFrom = scrollY
  let left = $state(0)
  let top = $state(0)

  // Kept within the window: it opens up or to the left where it must.
  $effect(() => {
    if (!menu) return
    const r = menu.getBoundingClientRect()
    left = Math.max(8, Math.min(x, innerWidth - r.width - 8))
    top = y + r.height > innerHeight - 8 ? Math.max(8, y - r.height) : y
    tick().then(() => buttons()[0]?.focus())
  })

  function buttons(): HTMLButtonElement[] {
    return menu ? [...menu.querySelectorAll<HTMLButtonElement>('button')] : []
  }

  // close reads what it needs first: the props go with the menu.
  function close(refocus = true) {
    const to = back
    onclose()
    if (refocus && to?.isConnected) to.focus()
  }

  function keys(e: KeyboardEvent) {
    const list = buttons()
    const i = list.indexOf(document.activeElement as HTMLButtonElement)
    let n = -1
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      return close()
    }
    if (e.key === 'Tab') return close(false)
    if (e.key === 'ArrowDown') n = (i + 1) % list.length
    else if (e.key === 'ArrowUp') n = (i - 1 + list.length) % list.length
    else if (e.key === 'Home') n = 0
    else if (e.key === 'End') n = list.length - 1
    else return
    e.preventDefault()
    list[n]?.focus()
  }
</script>

<svelte:window
  onpointerdown={(e) => !menu?.contains(e.target as Node) && close(false)}
  onscroll={() => Math.abs(scrollY - scrolledFrom) > 48 && close(false)}
  onresize={() => close(false)}
/>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<ul bind:this={menu} class="menu" role="menu" aria-label={label} style:left="{left}px" style:top="{top}px" onkeydown={keys}>
  {#each items as it (it.label)}
    <li role="none">
      <button
        type="button"
        role="menuitem"
        class="item t-body-l"
        aria-disabled={it.disabled ? 'true' : undefined}
        onclick={() => {
          if (it.disabled) return
          const run = it.run
          close()
          run()
        }}>{it.label}</button
      >
    </li>
  {/each}
</ul>

<style>
  .menu {
    position: fixed;
    z-index: 30;
    display: flex;
    flex-direction: column;
    min-width: 220px;
    max-width: calc(100vw - 16px);
    margin: 0;
    padding: 6px;
    list-style: none;
    border-radius: var(--radius-s);
    border: 1px solid var(--outline-2);
    background: var(--surface-3);
  }
  .item {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 40px;
    padding: 6px 12px;
    border: 0;
    border-radius: var(--radius-s);
    background: transparent;
    color: var(--ink);
    text-align: left;
    cursor: pointer;
  }
  .item:hover:not([aria-disabled]),
  .item:focus-visible {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .item:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .item[aria-disabled] {
    color: color-mix(in srgb, var(--ink) 38%, transparent);
    cursor: default;
  }
</style>
