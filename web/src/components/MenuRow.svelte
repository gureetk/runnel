<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A row of a settings block that opens a menu of one choice: its label, a
     line under it, and its value at its end. With the keyboard: Enter or Down
     opens it on the chosen item; the arrows, Home and End move; Enter
     chooses; Escape closes and Tab leaves. -->
<script lang="ts" generics="V extends string">
  import Icon from './Icon.svelte'
  import { check, chevD } from '../lib/icons.ts'

  let {
    label,
    line,
    options,
    value,
    text,
    disabled = false,
    quiet = false,
    onchange,
  }: {
    label: string
    line?: string
    options: readonly { value: V; label: string }[]
    value: V
    text: string
    disabled?: boolean
    // The value is said by the line under the label, not again at the end.
    quiet?: boolean
    onchange: (v: V) => void
  } = $props()

  let open = $state(false)
  let button = $state<HTMLButtonElement>()
  let menu = $state<HTMLUListElement>()
  const id = $props.id()

  function items(): HTMLElement[] {
    return menu ? [...menu.querySelectorAll<HTMLElement>('[role=menuitemradio]')] : []
  }

  async function show() {
    open = true
    await Promise.resolve()
    const i = options.findIndex((o) => o.value === value)
    const list = items()
    list[Math.max(0, i)]?.focus()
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

<svelte:window onclick={(e) => open && !button?.parentElement?.contains(e.target as Node) && hide(false)} />

<div class="wrap">
  <button
    bind:this={button}
    class="row"
    class:two={!!line}
    type="button"
    {disabled}
    aria-haspopup="menu"
    aria-expanded={open}
    aria-controls={open ? `${id}-menu` : undefined}
    aria-label="{label}: {text}"
    onclick={() => (open ? hide() : show())}
    onkeydown={(e) => {
      if (e.key === 'ArrowDown' && !open) {
        e.preventDefault()
        show()
      }
    }}
  >
    <span class="text">
      <span class="t-body-l">{label}</span>
      {#if line}<span class="t-body-m ink2">{line}</span>{/if}
    </span>
    <span class="trail t-body-m">{#if !quiet}{text}{/if}<Icon shape={chevD} /></span>
  </button>
  {#if open}
    <ul class="menu" role="menu" aria-label={label} id="{id}-menu" bind:this={menu} onkeydown={keys}>
      {#each options as o (o.value)}
        <li role="none">
          <button class="item t-body-m" type="button" role="menuitemradio" aria-checked={o.value === value} tabindex="-1" onclick={() => choose(o.value)}>
            <span class="mark">{#if o.value === value}<Icon shape={check} size={18} />{/if}</span>
            <span>{o.label}</span>
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .wrap {
    position: relative;
  }
  .row {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    width: 100%;
    min-height: 48px;
    padding: var(--space-2) var(--space-4);
    border: 0;
    border-radius: var(--radius-s);
    background: transparent;
    color: var(--ink);
    text-align: left;
    cursor: pointer;
  }
  .row.two {
    min-height: 64px;
  }
  .row::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
  }
  .row:hover::before {
    opacity: var(--state-hover);
  }
  .row:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .row:disabled {
    opacity: var(--state-disabled);
    cursor: default;
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .trail {
    flex: none;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    color: var(--ink-2);
  }
  .menu {
    position: absolute;
    z-index: 20;
    top: calc(100% - 4px);
    right: var(--space-2);
    display: flex;
    flex-direction: column;
    min-width: 220px;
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
</style>
