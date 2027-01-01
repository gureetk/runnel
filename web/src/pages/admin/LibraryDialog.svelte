<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Add a library, or edit one: its name, what it holds, whether its new
     items are on Home (D56), and its folders, chosen in the server's folder
     browser: added, taken out, or given the path they are at now
     (docs/04-api.md, section 8.2; docs/18-web-interface.md, section 5). -->
<script lang="ts">
  import { untrack } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import FolderBrowser from '../../components/FolderBrowser.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import LibraryKind from '../../components/LibraryKind.svelte'
  import Switch from '../../components/Switch.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError, type AdminLibrary, type Library, type Settings } from '../../lib/api.ts'
  import { addedToo, emptiedFolder, kindNames, movedLine, movingFolder, profileChange, profileOf, removingFolder } from '../../lib/libraryadmin.ts'
  import { close as closeIcon, folder as folderIcon, restart as undoIcon } from '../../lib/icons.ts'

  type Kind = Library['kind']

  let {
    open = $bindable(false),
    library,
    names,
    animeSettings,
    token,
    onsaved,
    onanimechanged,
  }: {
    open?: boolean
    // The library to edit, or null to add one.
    library: AdminLibrary | null
    // The other libraries' names, which this one cannot take.
    names: string[]
    animeSettings: Settings['anime_files'] | null
    token: string
    onsaved: (l: AdminLibrary, added: boolean) => void
    onanimechanged: (settings: Settings) => void
  } = $props()

  // The dialog starts from the library as it was when it opened.
  const start = untrack(() => library)
  let name = $state(start?.name ?? kindNames.movies)
  let kind = $state<Kind>(start?.kind ?? 'movies')
  let anime = $state(start?.profile === 'anime')
  let onHome = $state(start?.new_on_home ?? true)
  // to is the path a folder was given here: it moved (move_roots).
  let kept = $state<{ id: number; path: string; available: boolean; to?: string }[]>(
    start?.roots.map((r) => ({ id: r.id, path: r.path, available: r.available })) ?? [],
  )
  let added = $state<string[]>([])
  // The folder whose new path is being chosen in the browser, by id.
  let moving = $state<number | null>(null)
  let path = $state('/')
  let chosen = $state<string | null>(null)
  let nameError = $state('')
  let message = $state('')
  let busy = $state(false)
  let nameField = $state<HTMLInputElement>()

  const folder = $derived(chosen ?? path)
  const folders = $derived([...kept.map((r) => r.to ?? r.path), ...added])
  const removed = $derived(start ? start.roots.filter((r) => !kept.some((k) => k.id === r.id)) : [])
  const moved = $derived(kept.filter((r) => r.to !== undefined))
  const movingOne = $derived(kept.find((r) => r.id === moving))

  function kindChanged(k: Kind, before: Kind) {
    if (!start && name === kindNames[before]) name = kindNames[k]
  }

  function addFolder() {
    message = ''
    // A folder that was removed here and is added again is put back as it
    // was: what has been watched of it stays.
    const back = removed.find((r) => r.path === folder)
    if (folders.includes(folder)) message = `${folder} is in this library already.`
    else if (folders.length >= 32) message = 'A library has at most 32 folders.'
    else if (back) kept = [...kept, { id: back.id, path: back.path, available: back.available }]
    else added = [...added, folder]
  }

  // The folder being moved is at the path chosen in the browser.
  function moveHere() {
    message = ''
    const r = movingOne
    if (!r) return
    if (folder === r.path) r.to = undefined
    else if (folders.includes(folder)) {
      message = `${folder} is in this library already.`
      return
    } else r.to = folder
    moving = null
  }

  async function save() {
    if (busy) return
    nameError = ''
    message = ''
    const n = name.trim()
    if (!n) nameError = 'Enter a name.'
    else if (names.includes(n)) nameError = 'There is a library with that name already.'
    if (nameError) return nameField?.focus()
    if (!folders.length) {
      message = start ? 'A library keeps at least one folder.' : 'Add a folder first: choose it above, then Add this folder.'
      return
    }
    busy = true
    try {
      if (start) {
        const l = await api.changeLibrary(token, start.id, {
          name: n,
          kind,
          profile: profileChange(start.profile, kind, anime),
          new_on_home: onHome,
          add_roots: added.length ? added : undefined,
          remove_roots: removed.length ? removed.map((r) => r.id) : undefined,
          move_roots: moved.length ? moved.map((r) => ({ id: r.id, path: r.to as string })) : undefined,
        })
        onsaved(l, false)
      } else {
        const l = await api.addLibrary(token, { name: n, kind, profile: profileOf(kind, anime), new_on_home: onHome, roots: added })
        onsaved(l, true)
      }
      open = false
    } catch (err) {
      if (!(err instanceof ApiError)) message = String(err)
      else if (err.code === 'conflict' && err.message.includes('name')) {
        nameError = 'There is a library with that name already.'
        nameField?.focus()
      } else if (err.code === 'conflict') message = 'One of the folders is, holds or lies inside a folder that a library scans already.'
      else if (err.code === 'bad_request' && err.message.startsWith('not a folder')) message = 'The server cannot open one of the folders.'
      else if (err.code === 'bad_request' && err.message.startsWith('a name')) {
        nameError = 'A name has 1 to 40 characters, and no space at either end.'
        nameField?.focus()
      } else if (err.status === 404) message = 'This library was removed meanwhile.'
      else if (err.status === 0) message = "Can't reach the server. Try again."
      else message = err.message
    } finally {
      busy = false
    }
  }
</script>

<Dialog bind:open title={start ? `Edit ${start.name}` : 'Add a library'} width={560}>
  <TextField label="Name" bind:value={name} bind:input={nameField} error={nameError} />
  <LibraryKind bind:kind bind:anime {animeSettings} {token} from={start?.kind} onchange={kindChanged} {onanimechanged} />
  <Switch label="New items on Home" bind:on={onHome}>
    {onHome ? "What is added to it shows in Home's Recently added." : 'What is added to it shows in the library, not on Home.'}
  </Switch>
  {#if kind === 'videos' && !start}
    <p class="t-body-m ink2">A home-videos library is matched to nothing, so it cannot be made mixed later.</p>
  {/if}
  <div class="folders">
    <span class="t-label-l">Folders in this library</span>
    {#if folders.length}
      <ul>
        {#each kept as r (r.id)}
          <li class:moving={moving === r.id}>
            <span class="t-body-m path">{r.to !== undefined ? movedLine({ path: r.path, to: r.to }) : r.path + (r.available ? '' : ' · away')}</span>
            <span class="acts">
              {#if r.to !== undefined}
                <IconButton icon={undoIcon} label="Leave {r.path} where it was" onclick={() => (r.to = undefined)} />
              {:else}
                <IconButton icon={folderIcon} label="{r.path} is at another path now" onclick={() => (moving = moving === r.id ? null : r.id)} />
              {/if}
              <IconButton
                icon={closeIcon}
                label="Remove {r.path}"
                onclick={() => {
                  if (moving === r.id) moving = null
                  kept = kept.filter((k) => k.id !== r.id)
                }}
              />
            </span>
          </li>
        {/each}
        {#each added as p (p)}
          <li>
            <span class="t-body-m path">{p} · new</span>
            <IconButton icon={closeIcon} label="Remove {p}" onclick={() => (added = added.filter((a) => a !== p))} />
          </li>
        {/each}
      </ul>
    {:else}
      <p class="t-body-m ink2">None yet. Choose one below, then Add this folder.</p>
    {/if}
    {#if removed.length}
      <p class="t-body-m warn">{removingFolder}</p>
      <p class="t-body-m warn">{emptiedFolder}</p>
      {#if added.length}
        <p class="t-body-m warn">{addedToo}</p>
      {/if}
    {/if}
    {#if moved.length || movingOne}
      <p class="t-body-m ink2">{movingFolder}</p>
    {/if}
  </div>
  <FolderBrowser {token} bind:path bind:chosen />
  <div class="add">
    <span class="t-body-m path">{folder}</span>
    {#if movingOne}
      <span class="acts">
        <Button variant="text" onclick={() => (moving = null)}>Cancel</Button>
        <Button variant="tonal" onclick={moveHere}>{movingOne.path} is here now</Button>
      </span>
    {:else}
      <Button variant="tonal" onclick={addFolder}>Add this folder</Button>
    {/if}
  </div>
  {#if message}<Banner kind="error">{message}</Banner>{/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={save}>{start ? 'Save' : 'Add library'}</Button>
  {/snippet}
</Dialog>

<style>
  .folders {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    border-radius: var(--radius-s);
    background: var(--surface-2);
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: 2px 4px 2px 16px;
  }
  li.moving {
    outline: 2px solid var(--primary);
    outline-offset: -2px;
    border-radius: var(--radius-s);
  }
  .acts {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    flex: none;
  }
  .path {
    overflow-wrap: anywhere;
    min-width: 0;
  }
  .ink2 {
    color: var(--ink-2);
    margin: 0;
  }
  .warn {
    margin: 0;
    color: var(--warn);
  }
  .add {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
