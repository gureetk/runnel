<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's second step: a library, from the server's own folders
     (docs/18-web-interface.md, section 5; A1). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import FolderBrowser from '../../components/FolderBrowser.svelte'
  import LibraryKind from '../../components/LibraryKind.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError, type Library } from '../../lib/api.ts'
  import { profileOf } from '../../lib/libraryadmin.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { setup } from '../../lib/setup.svelte.ts'
  import { libraries } from '../../lib/libraries.svelte.ts'

  type Kind = Library['kind']
  const named: Record<Kind, string> = { movies: 'Films', shows: 'Shows', mixed: 'Films and shows', videos: 'Home videos' }

  let kind = $state<Kind>('movies')
  let anime = $state(false)
  let name = $state(named.movies)
  let path = $state('/')
  let chosen = $state<string | null>(null)
  let nameError = $state('')
  let message = $state('')
  let busy = $state(false)
  let nameField = $state<HTMLInputElement>()

  const token = $derived(session.current?.token ?? '')
  const folder = $derived(chosen ?? path)
  const added = $derived(setup.libraries ?? [])

  // The name follows the kind until it is typed.
  function kindChanged(k: Kind, before: Kind) {
    if (name === named[before]) name = named[k]
  }

  async function add() {
    if (busy) return
    nameError = ''
    message = ''
    const n = name.trim()
    if (!n) nameError = 'Enter a name.'
    else if (added.some((l) => l.name === n)) nameError = 'There is a library with that name already.'
    if (nameError) return nameField?.focus()
    busy = true
    try {
      await api.addLibrary(token, { name: n, kind, profile: profileOf(kind, anime), roots: [folder] })
      setup.pass('library')
      await Promise.all([setup.load(token).catch(() => {}), libraries.load(true)])
      here.go('/setup/key')
    } catch (err) {
      if (!(err instanceof ApiError)) message = String(err)
      else if (err.code === 'conflict' && err.message.includes('name')) {
        nameError = 'There is a library with that name already.'
        nameField?.focus()
      } else if (err.code === 'conflict') message = `${folder} is, holds or lies inside a folder that a library scans already. Choose another.`
      else if (err.code === 'bad_request' && err.message.startsWith('not a folder')) message = `The server cannot open ${folder}.`
      else if (err.code === 'bad_request' && err.message.startsWith('a name')) {
        nameError = 'A name has 1 to 40 characters, and no space at either end.'
        nameField?.focus()
      } else if (err.status === 0) message = "Can't reach the server. Check that it is running, then try again."
      else message = err.message
    } finally {
      busy = false
    }
  }

  function skip() {
    setup.pass('library')
    here.go('/setup/key')
  }
</script>

<h1 class="t-headline" tabindex="-1">Add a library</h1>
<p class="t-body-l ink2">
  A library is a folder on this server: of films, of shows, of both, or of home videos. You can add more, and more folders to
  each, later.
</p>
{#if added.length}
  <ul class="added t-body-m">
    {#each added as l (l.id)}
      <li><span class="t-title-s">{l.name}</span> <span class="ink2 tnum">{l.roots.map((r) => r.path).join(', ')}</span></li>
    {/each}
  </ul>
{/if}
<TextField label="Name" bind:value={name} bind:input={nameField} width="420px" error={nameError} />
<LibraryKind
  bind:kind
  bind:anime
  animeSettings={setup.settings?.anime_files}
  {token}
  onchange={kindChanged}
  onanimechanged={(s) => (setup.settings = s)}
/>
{#if token}<FolderBrowser {token} bind:path bind:chosen />{/if}
<p class="t-body-m">The folder: <span class="tnum folder">{folder}</span></p>
{#if message}<Banner kind="error">{message}</Banner>{/if}
<div class="actions">
  <Button variant="primary" {busy} onclick={add}>{busy ? 'Adding…' : added.length ? 'Add it and continue' : 'Add library and continue'}</Button>
  <Button variant="text" onclick={skip}>{added.length ? 'Continue' : 'Skip for now'}</Button>
</div>

<style>
  .added {
    list-style: none;
    margin: 0;
    padding: var(--space-3) var(--space-4);
    border-radius: var(--radius-s);
    background: var(--surface-1);
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    overflow-wrap: anywhere;
  }
  .folder {
    overflow-wrap: anywhere;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
