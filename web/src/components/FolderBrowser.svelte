<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The server's own folders, for choosing a library's: the folder shown,
     with a button up, and the folders in it, each with what it holds. A
     list to the keyboard: the arrows choose, passing over the folders that
     cannot be read, Enter or the right arrow goes in, the left arrow or
     Backspace goes up. A click chooses, a double click or the chevron goes
     in. -->
<script lang="ts">
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'
  import IconButton from './IconButton.svelte'
  import { api, ApiError, type Folders } from '../lib/api.ts'
  import { chevL, chevR, folder } from '../lib/icons.ts'
  import { entries } from '../lib/words.ts'
  import { nextFolder } from '../lib/libraryadmin.ts'

  let {
    token,
    path = $bindable('/'),
    chosen = $bindable(null),
  }: { token: string; path?: string; chosen?: string | null } = $props()

  const id = $props.id()
  let shown = $state<Folders | null>(null)
  let error = $state('')
  let loading = $state(false)
  let list = $state<HTMLElement>()
  // Where the keyboard goes once the next folder is listed: its first
  // folder, or the folder just left when going up.
  let after: string | null = null

  // The folder the keyboard is on: the chosen one, or the first that can be.
  const at = $derived.by(() => {
    const folders = shown?.folders ?? []
    const i = folders.findIndex((f) => f.path === chosen)
    return i >= 0 ? i : Math.max(0, nextFolder(folders, 0, 1))
  })

  $effect(() => {
    open(path)
  })

  $effect(() => {
    if (!shown || shown.path !== path || after === null) return
    const to = after
    after = null
    if (to) chosen = to
    tick().then(() => (list?.querySelector<HTMLElement>('[aria-selected="true"]') ?? list?.querySelector<HTMLElement>('[role="option"][tabindex="0"]'))?.focus())
  })

  async function open(p: string) {
    loading = true
    try {
      const f = await api.folders(token, p)
      if (f.path === path) shown = f
    } catch (e) {
      if (e instanceof ApiError && e.status === 404 && p !== '/') {
        error = e.message === 'the server cannot read this folder' ? `The server cannot read ${p}.` : `${p} is not a folder on the server.`
        path = p.slice(0, p.lastIndexOf('/')) || '/'
      } else {
        error = e instanceof ApiError && e.status === 0 ? "Can't reach the server." : e instanceof Error ? e.message : String(e)
      }
    } finally {
      loading = false
    }
  }

  function go(p: string) {
    error = ''
    chosen = null
    after = ''
    path = p
  }

  function up() {
    if (!shown?.parent) return
    error = ''
    chosen = null
    after = shown.path
    path = shown.parent
  }

  function choose(i: number) {
    const f = shown?.folders[i]
    if (!f?.readable) return
    chosen = f.path
    list?.querySelectorAll<HTMLElement>('[role="option"]')[i]?.focus()
  }

  function key(e: KeyboardEvent, i: number) {
    const folders = shown?.folders ?? []
    const f = folders[i]
    switch (e.key) {
      case 'ArrowDown':
        choose(nextFolder(folders, i + 1, 1))
        break
      case 'ArrowUp':
        choose(nextFolder(folders, i - 1, -1))
        break
      case 'Home':
        choose(nextFolder(folders, 0, 1))
        break
      case 'End':
        choose(nextFolder(folders, folders.length - 1, -1))
        break
      case 'Enter':
      case 'ArrowRight':
        if (f?.readable) go(f.path)
        break
      case 'ArrowLeft':
      case 'Backspace':
        up()
        break
      case ' ':
        choose(i)
        break
      default:
        return
    }
    e.preventDefault()
  }

  function click(e: MouseEvent, i: number) {
    const f = shown?.folders[i]
    if (!f?.readable) return
    if ((e.target as Element).closest('.in')) go(f.path)
    else choose(i)
  }
</script>

<div class="browser">
  <div class="where">
    <IconButton icon={chevL} label="Up a folder" disabled={!shown?.parent} onclick={up} />
    <span class="t-body-m tnum path" id="{id}-path">{path}</span>
  </div>
  <div class="box" aria-busy={loading}>
    {#if shown && shown.path === path}
      {#if shown.folders.length}
        <ul class="list" role="listbox" aria-labelledby="{id}-path" bind:this={list}>
          {#each shown.folders as f, i (f.path)}
            <li
              role="option"
              class="item"
              class:chosen={f.path === chosen}
              aria-selected={f.path === chosen}
              aria-disabled={!f.readable}
              tabindex={i === at ? 0 : -1}
              onclick={(e) => click(e, i)}
              ondblclick={() => f.readable && go(f.path)}
              onkeydown={(e) => key(e, i)}
            >
              <span class="lead"><Icon shape={folder} /></span>
              <span class="text">
                <span class="t-body-l name">{f.name}</span>
                <span class="t-body-m sub">{entries(f.entries)}</span>
              </span>
              {#if f.readable}<span class="in" aria-hidden="true"><Icon shape={chevR} /></span>{/if}
            </li>
          {/each}
        </ul>
      {:else}
        <p class="t-body-m ink2 none">No folders in here.</p>
      {/if}
    {:else if !error}
      <p class="t-body-m ink2 none">Looking…</p>
    {/if}
  </div>
  {#if shown?.truncated && shown.path === path}<p class="t-body-m ink2">Only the first 500 folders are shown.</p>{/if}
  {#if error}<p class="t-body-m err" role="alert">{error}</p>{/if}
</div>

<style>
  .browser {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .where {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 var(--space-1);
    min-width: 0;
  }
  .path {
    overflow-wrap: anywhere;
  }
  .box {
    border-radius: var(--radius-s);
    box-shadow: inset 0 0 0 var(--hairline) var(--outline-2);
    padding: var(--space-1);
    max-height: 312px;
    overflow-y: auto;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 64px;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-s);
    color: var(--ink);
    cursor: pointer;
    user-select: none;
  }
  .item::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    pointer-events: none;
  }
  .item:hover::before {
    opacity: var(--state-hover);
  }
  .item:focus-visible {
    outline-offset: -3px;
  }
  .item.chosen {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  .item[aria-disabled='true'] {
    opacity: var(--state-disabled);
    cursor: default;
  }
  .lead,
  .in {
    display: flex;
    flex: none;
    color: var(--ink-2);
  }
  .chosen .lead,
  .chosen .in,
  .chosen .sub {
    color: var(--on-primary-c);
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    overflow-wrap: anywhere;
  }
  .sub {
    color: var(--ink-2);
  }
  .in {
    margin: -8px -8px -8px 0;
    padding: 8px;
    border-radius: 50%;
  }
  .none {
    padding: var(--space-4);
  }
  .err {
    color: var(--error);
    padding: 0 var(--space-1);
  }
</style>
