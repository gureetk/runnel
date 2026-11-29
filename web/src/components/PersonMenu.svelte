<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The avatar's menu: who is signed in, switching person, signing out. -->
<script lang="ts">
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import { plus, signout } from '../lib/icons.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'

  let { up = false }: { up?: boolean } = $props()
  let open = $state(false)
  let button = $state<HTMLButtonElement>()
  let menu = $state<HTMLDivElement>()
  const person = $derived(session.current)

  function items(): HTMLElement[] {
    return menu ? [...menu.querySelectorAll<HTMLElement>('[role=menuitem]')] : []
  }

  async function toggle() {
    open = !open
    if (open) {
      await Promise.resolve()
      items()[0]?.focus()
    }
  }

  function close(refocus = true) {
    open = false
    if (refocus) button?.focus()
  }

  function keys(e: KeyboardEvent) {
    const list = items()
    const i = list.indexOf(document.activeElement as HTMLElement)
    if (e.key === 'Escape') {
      e.preventDefault()
      close()
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      list[(i + (e.key === 'ArrowDown' ? 1 : list.length - 1)) % list.length]?.focus()
    } else if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault()
      list[e.key === 'Home' ? 0 : list.length - 1]?.focus()
    } else if (e.key === 'Tab') {
      close(false)
    }
  }

  function switchPerson() {
    close(false)
    session.choose(null)
    here.go('/who')
  }

  function addPerson() {
    close(false)
    here.go('/sign-in?add=1')
  }

  async function signOut() {
    close(false)
    if (person) await session.signOut(person.id)
    here.go(session.people.length ? '/who' : '/sign-in', { replace: true })
  }
</script>

<svelte:window onclick={(e) => open && !(e.target as Element).closest('.person') && close(false)} />

{#if person}
  <div class="person">
    <button
      bind:this={button}
      class="me"
      type="button"
      aria-haspopup="menu"
      aria-expanded={open}
      aria-label="{person.name}: switch person or sign out"
      onclick={toggle}
    >
      <Avatar id={person.id} name={person.name} />
    </button>
    {#if open}
      <div class="menu" class:up bind:this={menu} role="menu" tabindex="-1" aria-label={person.name} onkeydown={keys}>
        <p class="who t-title-s">{person.name}</p>
        {#if session.people.length > 1}
          <button type="button" role="menuitem" class="item t-body-l" onclick={switchPerson}>
            <span class="lead"><Avatar id={person.id} name={person.name} size={24} /></span>Switch person
          </button>
        {/if}
        <button type="button" role="menuitem" class="item t-body-l" onclick={addPerson}>
          <span class="lead"><Icon shape={plus} /></span>Add person
        </button>
        <button type="button" role="menuitem" class="item t-body-l" onclick={signOut}>
          <span class="lead"><Icon shape={signout} /></span>Sign out
        </button>
      </div>
    {/if}
  </div>
{/if}

<style>
  .person {
    position: relative;
  }
  .me {
    display: flex;
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: transparent;
    cursor: pointer;
  }
  .menu {
    position: absolute;
    left: calc(100% + 12px);
    bottom: 0;
    z-index: 20;
    display: flex;
    flex-direction: column;
    min-width: 220px;
    padding: 6px;
    border-radius: var(--radius-s);
    background: var(--surface-3);
    border: var(--hairline) solid var(--outline-2);
  }
  .menu.up {
    left: auto;
    right: 0;
    bottom: auto;
    top: calc(100% + 8px);
  }
  .who {
    padding: 8px 12px;
    overflow-wrap: anywhere;
  }
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-3);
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
    outline-offset: -3px;
  }
  .lead {
    display: flex;
    color: var(--ink-2);
  }
</style>
