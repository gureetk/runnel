<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A filter chip that opens a menu of one choice among several, such as a
     genre or a sort. Filled while it holds a choice other than its first.
     With the keyboard: Enter or Down opens it on the chosen item; the
     arrows, Home and End move; Enter chooses; Escape closes. The menu is
     placed on the screen, not in the chip's row: on a phone the row scrolls
     sideways, and would cut the menu to its own height. -->
<script lang="ts" generics="V extends string">
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'
  import { check, chevD } from '../lib/icons.ts'

  let {
    label,
    options,
    value,
    text,
    onchange,
  }: {
    label: string
    options: readonly { value: V; label: string }[]
    value: V
    text: string
    onchange: (v: V) => void
  } = $props()

  let open = $state(false)
  let button = $state<HTMLButtonElement>()
  let menu = $state<HTMLUListElement>()
  let left = $state(0)
  let top = $state(0)
  const set = $derived(value !== options[0]?.value)
  const id = `menu-${Math.random().toString(36).slice(2, 8)}`

  function items(): HTMLElement[] {
    return menu ? [...menu.querySelectorAll<HTMLElement>('[role=menuitemradio]')] : []
  }

  // place puts the menu under the chip, kept within the window: it opens up
  // where there is no room under it.
  function place() {
    if (!button || !menu) return
    const chip = button.getBoundingClientRect()
    const { offsetWidth: width, offsetHeight: height } = menu
    left = Math.max(8, Math.min(chip.left, innerWidth - width - 8))
    const under = chip.bottom + 4
    top = under + height > innerHeight - 8 ? Math.max(8, Math.min(under, chip.top - 4 - height)) : under
  }

  async function show() {
    open = true
    await tick()
    place()
    const i = options.findIndex((o) => o.value === value)
    items()[Math.max(0, i)]?.focus()
  }

  function hide(refocus = true) {
    open = false
    if (refocus) button?.focus()
  }

  function choose(v: V) {
    hide()
    if (v !== value) onchange(v)
  }

  function keys(e: KeyboardEvent) {
    const list = items()
    const i = list.indexOf(document.activeElement as HTMLElement)
    let n = -1
    if (e.key === 'Escape') {
      e.preventDefault()
      hide()
      return
    }
    if (e.key === 'Tab') return hide(false)
    if (e.key === 'ArrowDown') n = (i + 1) % list.length
    else if (e.key === 'ArrowUp') n = (i - 1 + list.length) % list.length
    else if (e.key === 'Home') n = 0
    else if (e.key === 'End') n = list.length - 1
    else return
    e.preventDefault()
    list[n]?.focus()
  }
</script>

<!-- The menu follows its chip when the page or the chip's row scrolls. -->
<svelte:window
  onclick={(e) => open && !button?.parentElement?.contains(e.target as Node) && hide(false)}
  onscrollcapture={() => open && place()}
  onresize={() => open && place()}
/>

<div class="wrap">
  <button
    bind:this={button}
    class="chip"
    class:set
    type="button"
    aria-haspopup="menu"
    aria-expanded={open}
    aria-controls={open ? id : undefined}
    aria-label="{label}: {text}"
    onclick={() => (open ? hide() : show())}
    onkeydown={(e) => {
      if (e.key === 'ArrowDown' && !open) {
        e.preventDefault()
        show()
      }
    }}
  >
    <span>{text}</span>
    <Icon shape={chevD} size={18} />
  </button>
  {#if open}
    <ul class="menu" role="menu" aria-label={label} {id} bind:this={menu} style:left="{left}px" style:top="{top}px" onkeydown={keys}>
      {#each options as o (o.value)}
        <li role="none">
          <button class="item t-body-m" type="button" role="menuitemradio" aria-checked={o.value === value} tabindex="-1" onclick={() => choose(o.value)}>
            <span class="mark">{#if o.value === value}<Icon shape={check} size={18} />{/if}</span>
            <span class="name">{o.label}</span>
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .wrap {
    flex: none;
  }
  .chip {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    height: 32px;
    padding: 0 10px 0 16px;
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
  .chip.set {
    background: var(--primary-c);
    border-color: transparent;
    color: var(--on-primary-c);
  }
  .menu {
    position: fixed;
    z-index: 20;
    display: flex;
    flex-direction: column;
    min-width: 220px;
    max-width: calc(100vw - 16px);
    max-height: min(60vh, 420px);
    overflow-y: auto;
    margin: 0;
    padding: 6px;
    list-style: none;
    border-radius: var(--radius-s);
    border: 1px solid var(--outline-2);
    background: var(--surface-3);
  }
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-3);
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
  .item:hover,
  .item:focus-visible {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .item:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .mark {
    display: inline-flex;
    width: 18px;
    flex: none;
    color: var(--primary);
  }
  .name {
    white-space: nowrap;
  }
</style>
