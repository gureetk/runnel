<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Libraries, for admins: every library with its folders, its last scan and
     what it is doing, read again every 5 s; add, edit, scan, refresh and
     remove (docs/04-api.md, section 8.2; docs/18-web-interface.md,
     section 5). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import EmptyState from '../../components/EmptyState.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import Menu, { type MenuItem } from '../../components/Menu.svelte'
  import Status from '../../components/Status.svelte'
  import LibraryDialog from './LibraryDialog.svelte'
  import { api, ApiError, type AdminLibrary } from '../../lib/api.ts'
  import { items, kindNames, lastScan, removing, state as libraryState } from '../../lib/libraryadmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { libraries as shellLibraries } from '../../lib/libraries.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { more as moreIcon, plus } from '../../lib/icons.ts'

  const token = $derived(session.current?.token ?? '')
  let list = $state<AdminLibrary[] | null>(null)
  let failed = $state(false)
  let animeFiles = $state(false)
  let editing = $state<{ library: AdminLibrary | null; n: number } | null>(null)
  let dialogOpen = $state(false)
  let removingOne = $state<AdminLibrary | null>(null)
  let busy = $state(false)
  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)
  let opened = 0

  function load() {
    if (!token || document.hidden) return
    api
      .adminLibraries(token)
      .then((r) => {
        list = r.libraries
        failed = false
      })
      .catch(() => (failed = true))
  }
  $effect(() => {
    if (!token) return
    load()
    api
      .settings(token)
      .then((s) => (animeFiles = s.anime_files.enabled))
      .catch(() => {})
    const timer = setInterval(load, 5000)
    return () => clearInterval(timer)
  })

  function edit(library: AdminLibrary | null) {
    editing = { library, n: ++opened }
    dialogOpen = true
  }

  function saved(l: AdminLibrary, added: boolean) {
    snack.show(added ? `${l.name} added. Its first scan has started.` : `${l.name} saved`)
    load()
    shellLibraries.load(true)
  }

  async function scan(l: AdminLibrary) {
    try {
      await api.scan(token, l.id)
      snack.show(`${l.name} is being scanned`)
      load()
    } catch {
      snack.show('The scan could not be started. Try again.')
    }
  }

  async function refresh(l: AdminLibrary) {
    try {
      await api.refreshLibrary(token, l.id)
      snack.show(`Details are being fetched again for ${l.name}`)
    } catch (e) {
      snack.show(e instanceof ApiError && e.code === 'no_key' ? 'There is no metadata key to fetch details with.' : 'That did not work. Try again.')
    }
  }

  async function remove() {
    const l = removingOne
    if (!l) return
    busy = true
    try {
      await api.removeLibrary(token, l.id)
      snack.show(`${l.name} removed`)
    } catch (e) {
      snack.show(e instanceof ApiError && e.status === 404 ? `${l.name} was removed already.` : 'It could not be removed. Try again.')
    } finally {
      busy = false
      removingOne = null
      load()
      shellLibraries.load(true)
    }
  }

  function openMore(l: AdminLibrary, ev: MouseEvent) {
    const b = ev.currentTarget as HTMLElement
    const r = b.getBoundingClientRect()
    menu = {
      x: r.right - 240,
      y: r.bottom + 4,
      back: b,
      label: `More for ${l.name}`,
      items: [
        { label: 'Edit', run: () => edit(l) },
        { label: 'How names were read', run: () => here.go(`/server/libraries/${l.id}/names`) },
        { label: 'Refresh all details', run: () => refresh(l), disabled: l.kind === 'videos' },
        { label: 'Remove library', run: () => (removingOne = l) },
      ],
    }
  }

  const columns = [
    { key: 'library', label: 'Library' },
    { key: 'folders', label: 'Folders' },
    { key: 'scan', label: 'Last scan' },
    { key: 'state', label: 'State' },
    { key: 'act', label: '' },
  ] as const
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">Libraries</h1>
  <Button variant="primary" onclick={() => edit(null)}><Icon shape={plus} size={18} />Add a library</Button>
</div>

{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>The libraries could not be read.</Banner></div>
{/if}

{#if list && !list.length}
  <EmptyState title="There are no libraries yet" heading="h2">A library is a folder of films, of shows, of both, or of home videos on this server.</EmptyState>
{:else if list}
  <DataTable label="Libraries" {columns} rows={list}>
    {#snippet cell(l: AdminLibrary, key: string)}
      {#if key === 'library'}
        <span class="two"><span class="t-title-s">{l.name}</span><span class="sub">{kindNames[l.kind]}{l.profile === 'anime' ? ', as anime' : ''} · {items(l)}</span></span>
      {:else if key === 'folders'}
        <span class="two">
          {#each l.roots as r (r.id)}<span class="path" class:away={!r.available}>{r.path}{r.available ? '' : ' · away'}</span>{/each}
        </span>
      {:else if key === 'scan'}
        {@const s = lastScan(l)}
        <span class="two"><span class="tnum">{s.when}</span>{#if s.found}<span class="sub" class:error={s.error}>{s.found}</span>{/if}</span>
      {:else if key === 'state'}
        {@const st = libraryState(l)}
        <Status kind={st.tone}>{st.label}</Status>
      {:else}
        <span class="acts">
          <Button variant="text" onclick={() => scan(l)}>Scan</Button>
          <IconButton icon={moreIcon} label="More for {l.name}" onclick={(e) => openMore(l, e)} />
        </span>
      {/if}
    {/snippet}
  </DataTable>
  <p class="t-body-m note">
    Folders are watched, so a scan is needed only after changes made while the server was off. A folder that is away keeps its items, shown as
    away until it is back.
  </p>
{/if}

{#if editing}
  {#key editing.n}
    <LibraryDialog
      bind:open={dialogOpen}
      library={editing.library}
      names={(list ?? []).filter((l) => l.id !== editing?.library?.id).map((l) => l.name)}
      {animeFiles}
      {token}
      onsaved={saved}
    />
  {/key}
{/if}

<Dialog open={removingOne !== null} title="Remove {removingOne?.name ?? ''}?" onclose={() => (removingOne = null)}>
  <p class="t-body-l">{removingOne ? removing(removingOne) : ''}</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (removingOne = null)}>Cancel</Button>
    <Button variant="danger" {busy} onclick={remove}>Remove</Button>
  {/snippet}
</Dialog>

{#if menu}
  <Menu {...menu} onclose={() => (menu = null)} />
{/if}

<style>
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-4);
    margin-bottom: 28px;
  }
  h1 {
    margin: 0;
    outline: none;
  }
  .banner {
    margin-bottom: var(--space-5);
  }
  .two {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .sub {
    color: var(--ink-2);
  }
  .path {
    overflow-wrap: anywhere;
  }
  .away {
    color: var(--warn);
  }
  .error {
    color: var(--error);
  }
  .acts {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-1);
  }
  .note {
    margin: var(--space-3) var(--space-4) 0;
    color: var(--ink-2);
  }
</style>
