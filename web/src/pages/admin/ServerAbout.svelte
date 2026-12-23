<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- About, for admins: this server's name, address, version and metadata
     key, each changed here unless the server's environment sets it; the
     anime profile's two files (D54); Runnel's licence; and the notice TMDB
     asks of a client (docs/04-api.md, section 8.1;
     docs/06-library-and-metadata.md, sections 6.4 and 6.5). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Block from '../../components/Block.svelte'
  import Button from '../../components/Button.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Icon from '../../components/Icon.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Switch from '../../components/Switch.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError, type Settings, type Stats, type UpdateState } from '../../lib/api.ts'
  import { animeLine, every, keyLine, updateLine } from '../../lib/serveradmin.ts'
  import HowToUpdate from './HowToUpdate.svelte'
  import { server } from '../../lib/server.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { external } from '../../lib/icons.ts'

  let { stats }: { stats: Stats | null } = $props()

  const token = $derived(session.current?.token ?? '')
  const source = 'https://github.com/gureetk/runnel'
  const fixed = "Set by the server's environment."

  let settings = $state<Settings | null>(null)
  let problem = $state('')

  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.code === 'locked') return fixed
      if (e.status === 0) return "Can't reach the server. Try again."
      return e.message
    }
    return String(e)
  }

  let update = $state<UpdateState | null>(null)
  $effect(() => {
    if (!token) return
    api.settings(token).then(
      (s) => (settings = s),
      (e) => (problem = say(e)),
    )
    api.update(token).then((u) => (update = u), () => {})
  })

  // The name.
  let naming = $state(false)
  let name = $state('')
  let nameError = $state('')
  let savingName = $state(false)
  function openName() {
    name = settings?.server_name.value ?? server.info?.name ?? ''
    nameError = ''
    naming = true
  }
  async function saveName(value: string | null) {
    nameError = ''
    if (value !== null) {
      value = value.trim()
      if (!value || value.length > 40) {
        nameError = 'A name has 1 to 40 characters.'
        return
      }
    }
    savingName = true
    try {
      settings = await api.changeSettings(token, { server_name: value })
      naming = false
      await server.load()
      snack.show(value === null ? "The server's name is its host name again." : `The server is called ${value} now.`)
    } catch (e) {
      nameError = e instanceof ApiError && e.code === 'bad_request' ? 'A name has 1 to 40 characters, with no control characters.' : say(e)
    } finally {
      savingName = false
    }
  }

  // The metadata key.
  let keying = $state(false)
  let key = $state('')
  let keyError = $state('')
  let savingKey = $state(false)
  let removingKey = $state(false)
  function openKey() {
    key = ''
    keyError = ''
    keying = true
  }
  async function saveKey() {
    keyError = ''
    const k = key.trim()
    if (!k) {
      keyError = 'Enter the key from your TMDB account’s API settings.'
      return
    }
    savingKey = true
    try {
      settings = await api.changeSettings(token, { tmdb_key: k })
      key = ''
      keying = false
      snack.show('TMDB took the key. It is kept on the server.')
    } catch (e) {
      if (e instanceof ApiError && e.code === 'bad_key') keyError = 'TMDB refused this key.'
      else if (e instanceof ApiError && e.code === 'upstream') keyError = 'TMDB could not be reached. Try again.'
      else keyError = say(e)
    } finally {
      savingKey = false
    }
  }
  async function removeKey() {
    savingKey = true
    try {
      settings = await api.changeSettings(token, { tmdb_key: null })
      removingKey = false
      snack.show('The key is removed. Details already fetched stay.')
    } catch (e) {
      problem = say(e)
      removingKey = false
    } finally {
      savingKey = false
    }
  }

  // The anime files: turning them on is done at once, turning them off is
  // asked first, since it drops what was read from them.
  let askingOff = $state(false)
  let savingAnime = $state(false)
  async function setAnime(on: boolean) {
    savingAnime = true
    try {
      settings = await api.changeSettings(token, { anime_files: on })
      snack.show(on ? 'The anime files are being downloaded.' : 'The anime files are dropped.')
    } catch (e) {
      problem = say(e)
    } finally {
      savingAnime = false
      askingOff = false
    }
  }
  // The switch stays enabled while a change is saved, so that the focus
  // stays on it; a turn meanwhile is not taken.
  function turnAnime(on: boolean) {
    if (savingAnime) return
    if (on) setAnime(true)
    else askingOff = true
  }

  // place is a project's address without its scheme: "github.com/a/b".
  const place = (u: string) => {
    try {
      const x = new URL(u)
      return (x.host + x.pathname).replace(/\/$/, '')
    } catch {
      return u
    }
  }
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">About</h1>
</div>

{#if problem}<Banner kind="error">{problem}</Banner>{/if}

<Block title="This server">
  <SettingRow label="Name" line={settings?.server_name.locked ? fixed : 'Devices show it. Without one set, it is the host name.'}>
    {#snippet trail()}
      <span class="value">{server.info?.name ?? ''}</span>
      {#if settings && !settings.server_name.locked}<Button variant="text" onclick={openName}>Change</Button>{/if}
    {/snippet}
  </SettingRow>
  <SettingRow label="Address" line="As this browser reaches it">
    {#snippet trail()}<span class="value">{location.origin}</span>{/snippet}
  </SettingRow>
  <SettingRow label="Version">
    {#snippet trail()}<span class="value tnum">{stats?.version ?? server.info?.version ?? ''}</span>{/snippet}
  </SettingRow>
  {#if update}
    <SettingRow label="Newer release">
      {updateLine(update)}{#if update.newer}. <HowToUpdate install={update.install} current={update.current} newest={update.newest} />{/if}
      {#snippet trail()}
        {#if update?.newer && update.url}<a class="link" href={update.url} target="_blank" rel="noopener noreferrer">What is new<Icon shape={external} size={18} /></a>{/if}
      {/snippet}
    </SettingRow>
    {#if update.error && update.checked_at !== null}<p class="t-body-m error lineup">The last check failed: {update.error}</p>{/if}
  {/if}
  <SettingRow label="Metadata key" line={settings ? (settings.tmdb_key.locked ? `${keyLine(settings.tmdb_key)}. ${fixed}` : keyLine(settings.tmdb_key)) : undefined}>
    {#snippet trail()}
      {#if settings && !settings.tmdb_key.locked}
        {#if settings.tmdb_key.set}<Button variant="text" onclick={() => (removingKey = true)}>Remove</Button>{/if}
        <Button variant="text" onclick={openKey}>{settings.tmdb_key.set ? 'Change' : 'Add a key'}</Button>
      {/if}
    {/snippet}
  </SettingRow>
</Block>

{#if settings}
  <Block
    title="Anime files"
    note="Libraries with the anime profile number series by them. Nothing is downloaded until an admin agrees here."
  >
    <Switch label="Download the anime files" bind:on={() => settings?.anime_files.enabled ?? false, turnAnime}>
      Two lists that map anime titles and episode numbers to TMDB's, fetched from their projects.
    </Switch>
    {#each settings.anime_files.files ?? [] as f (f.name)}
      <div class="file">
        <span class="t-body-l">{f.name}</span>
        <span class="t-body-m ink2">
          From <a class="link" href={f.source} target="_blank" rel="noopener noreferrer">{place(f.source)}<Icon shape={external} size={16} /></a>.
          {f.licence ? `${f.licence}.` : 'It names no licence.'}
          {every(f.every_days)}.
        </span>
        {#if settings.anime_files.enabled}<span class="t-body-m ink2">{animeLine(f)}</span>{/if}
        {#if f.error}<span class="t-body-m error">{f.error}</span>{/if}
      </div>
    {/each}
  </Block>
{/if}

<Block title="Runnel">
  <SettingRow label="Licence and source code" line="Runnel is free software under the GNU General Public License, version 3 or later.">
    {#snippet trail()}<a class="link" href={source} target="_blank" rel="noopener noreferrer">Source code<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
  <SettingRow label="Open-source licences" line="Svelte, the Figtree typeface, SQLite and its Go driver, and Go's own libraries.">
    {#snippet trail()}<a class="link" href="/licences.txt" target="_blank" rel="noopener">Read them<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
</Block>

<Block title="Details from TMDB">
  <SettingRow label="This product uses the TMDB API but is not endorsed or certified by TMDB.">
    {#snippet trail()}<a class="link" href="https://www.themoviedb.org/" target="_blank" rel="noopener noreferrer">TMDB<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
</Block>

<Dialog bind:open={naming} title="The server's name">
  <form id="name-form" class="form" onsubmit={(e) => (e.preventDefault(), saveName(name))} novalidate>
    <p class="t-body-m ink2">Devices show it in their list of servers. 1 to 40 characters.</p>
    <TextField label="Name" bind:value={name} autocomplete="off" error={nameError} />
  </form>
  {#snippet actions()}
    <Button variant="text" onclick={() => saveName(null)}>Use the host name</Button>
    <Button variant="text" onclick={() => (naming = false)}>Cancel</Button>
    <Button variant="primary" type="submit" form="name-form" busy={savingName}>Save</Button>
  {/snippet}
</Dialog>

<Dialog bind:open={keying} title="Metadata key">
  <form id="key-form" class="form" onsubmit={(e) => (e.preventDefault(), saveKey())} novalidate>
    <p class="t-body-m ink2">
      TMDB's API read access token or its API key, from your TMDB account's API settings. It is checked with TMDB before it is kept, and is
      never shown again.
    </p>
    <TextField label="TMDB API key" type="password" bind:value={key} autocomplete="off" error={keyError} />
  </form>
  {#snippet actions()}
    <Button variant="text" onclick={() => (keying = false)}>Cancel</Button>
    <Button variant="primary" type="submit" form="key-form" busy={savingKey}>Check and keep it</Button>
  {/snippet}
</Dialog>

<Dialog bind:open={removingKey} title="Remove the metadata key?">
  <p class="t-body-m">New titles then come from the files' names alone. Details already fetched stay.</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (removingKey = false)}>Cancel</Button>
    <Button variant="danger" busy={savingKey} onclick={removeKey}>Remove</Button>
  {/snippet}
</Dialog>

<Dialog bind:open={askingOff} title="Stop using the anime files?">
  <p class="t-body-m">
    Everything read from them is dropped, and series in anime libraries are numbered again without them. Matches already made by them stay.
  </p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (askingOff = false)}>Cancel</Button>
    <Button variant="danger" busy={savingAnime} onclick={() => setAnime(false)}>Stop using them</Button>
  {/snippet}
</Dialog>

<style>
  .head {
    margin-bottom: var(--space-6);
  }
  .value {
    color: var(--ink);
    overflow-wrap: anywhere;
  }
  .file {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: var(--space-2) var(--space-4);
  }
  .error {
    color: var(--error);
    overflow-wrap: anywhere;
  }
  .link {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    color: var(--primary);
    font-weight: 500;
    white-space: nowrap;
  }
  .file .link {
    display: inline;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .file .link :global(svg) {
    display: inline-block;
    vertical-align: -3px;
    margin-left: 2px;
  }
  .link:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
    border-radius: var(--radius-xs, 4px);
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
  }
  .lineup {
    padding: 0 var(--space-4) var(--space-2);
  }
</style>
