<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Add a library, or edit one: its name, what it holds, whether its new
     items are on Home (D56), and its folders, chosen in the server's folder
     browser (docs/04-api.md, section 8.2; docs/18-web-interface.md,
     section 5). -->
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
  import { api, ApiError, type AdminLibrary, type Library } from '../../lib/api.ts'
  import { kindNames } from '../../lib/libraryadmin.ts'
  import { close as closeIcon } from '../../lib/icons.ts'

  type Kind = Library['kind']

  let {
    open = $bindable(false),
    library,
    names,
    animeFiles,
    token,
    onsaved,
  }: {
    open?: boolean
    // The library to edit, or null to add one.
    library: AdminLibrary | null
    // The other libraries' names, which this one cannot take.
    names: string[]
    animeFiles: boolean
    token: string
    onsaved: (l: AdminLibrary, added: boolean) => void
  } = $props()

  // The dialog starts from the library as it was when it opened.
  const start = untrack(() => library)
  let name = $state(start?.name ?? kindNames.movies)
  let kind = $state<Kind>(start?.kind ?? 'movies')
  let anime = $state(start?.profile === 'anime')
  let onHome = $state(start?.new_on_home ?? true)
  let kept = $state(start?.roots.map((r) => ({ id: r.id, path: r.path, available: r.available })) ?? [])
  let added = $state<string[]>([])
  let path = $state('/')
  let chosen = $state<string | null>(null)
  let nameError = $state('')
  let message = $state('')
  let busy = $state(false)
  let nameField = $state<HTMLInputElement>()

  const folder = $derived(chosen ?? path)
  const folders = $derived([...kept.map((r) => r.path), ...added])
  const removed = $derived(start ? start.roots.filter((r) => !kept.some((k) => k.id === r.id)) : [])

  function kindChanged(k: Kind, before: Kind) {
    if (!start && name === kindNames[before]) name = kindNames[k]
  }

  function addFolder() {
    message = ''
    if (folders.includes(folder)) message = `${folder} is in this library already.`
    else if (folders.length >= 32) message = 'A library has at most 32 folders.'
    else added = [...added, folder]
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
    const profile = anime && (kind === 'shows' || kind === 'mixed') ? 'anime' : 'default'
    try {
      if (start) {
        const l = await api.changeLibrary(token, start.id, {
          name: n,
          kind,
          profile,
          new_on_home: onHome,
          add_roots: added.length ? added : undefined,
          remove_roots: removed.length ? removed.map((r) => r.id) : undefined,
        })
        onsaved(l, false)
      } else {
        const l = await api.addLibrary(token, { name: n, kind, profile, new_on_home: onHome, roots: added })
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
  <LibraryKind bind:kind bind:anime {animeFiles} from={start?.kind} onchange={kindChanged} />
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
          <li>
            <span class="t-body-m path">{r.path}{r.available ? '' : ' · away'}</span>
            <IconButton icon={closeIcon} label="Remove {r.path}" onclick={() => (kept = kept.filter((k) => k.id !== r.id))} />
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
      <p class="t-body-m warn">Removing a folder removes what was built from it, with everyone's progress in it. The files stay on disk.</p>
    {/if}
  </div>
  <FolderBrowser {token} bind:path bind:chosen />
  <div class="add">
    <span class="t-body-m path">{folder}</span>
    <Button variant="tonal" onclick={addFolder}>Add this folder</Button>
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
