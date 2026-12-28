<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Libraries, for admins: every library with its folders, its last scan and
     what it is doing, read again every 5 s; add, edit, scan, refresh and
     remove, and a scan whose changes are held, to look at and let through
     (docs/04-api.md, section 8.2; docs/18-web-interface.md, section 5). -->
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
  import { api, ApiError, type AdminLibrary, type HeldBuild, type Settings } from '../../lib/api.ts'
  import {
    heldChanged,
    heldExample,
    heldFolder,
    heldLine,
    heldSince,
    items,
    kindName,
    lastScan,
    letThrough,
    removing,
    state as libraryState,
  } from '../../lib/libraryadmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { libraries as shellLibraries } from '../../lib/libraries.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { more as moreIcon, plus } from '../../lib/icons.ts'
  import { poll } from '../../lib/poll.ts'

  const token = $derived(session.current?.token ?? '')
  let list = $state<AdminLibrary[] | null>(null)
  let failed = $state(false)
  let animeSettings = $state<Settings['anime_files'] | null>(null)
  let editing = $state<{ library: AdminLibrary | null; n: number } | null>(null)
  let dialogOpen = $state(false)
  let removingOne = $state<AdminLibrary | null>(null)
  let busy = $state(false)
  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)
  let opened = 0

  // A scan whose changes are held: the library whose dialog is open, by
  // id, so that the dialog shows what the server says now. Overview's
  // banner opens it by the address.
  type Held = AdminLibrary & { held: HeldBuild }
  const heldOnes = $derived((list ?? []).filter((l): l is Held => l.held !== null))
  let looking = $state<number | null>(null)
  const looked = $derived(heldOnes.find((l) => l.id === looking) ?? null)
  // Once nothing is held any more, the dialog does not open by itself
  // when something is held again.
  $effect(() => {
    if (looking !== null && list && !looked) looking = null
  })
  $effect(() => {
    const id = Number(here.query.get('held'))
    if (!id || !list) return
    if (list.some((l) => l.id === id && l.held)) looking = id
    here.go('/server/libraries', { replace: true })
  })

  function load() {
    if (!token || document.hidden) return
    return api
      .adminLibraries(token)
      .then((r) => {
        list = r.libraries
        failed = false
      })
      .catch(() => (failed = true))
  }
  $effect(() => {
    if (!token) return
    api
      .settings(token)
      .then((s) => (animeSettings = s.anime_files))
      .catch(() => {})
    return poll(load, 5000)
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

  // Lets the held changes through. The number shown stands for what was
  // shown: the server refuses it when what is held has changed since, and
  // lets through, folder by folder, no more than was shown. The list is
  // read again either way.
  async function allow() {
    const l = looked
    if (!l) return
    busy = true
    try {
      await api.scan(token, l.id, l.held.removes)
      snack.show(letThrough(l))
    } catch (e) {
      snack.show(
        e instanceof ApiError && e.status === 404
          ? `${l.name} was removed already.`
          : e instanceof ApiError && e.status === 409
            ? heldChanged
            : 'The scan could not be started. Try again.',
      )
    } finally {
      busy = false
      looking = null
      load()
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
        ...(l.held ? [{ label: 'Look at the held scan', run: () => (looking = l.id) }] : []),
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

{#each heldOnes as l (l.id)}
  <div class="banner"><Banner action="Look at it" onaction={() => (looking = l.id)}>{heldLine(l)}</Banner></div>
{/each}

{#if list && !list.length}
  <EmptyState title="There are no libraries yet" heading="h2">A library is a folder of films, of shows, of both, or of home videos on this server.</EmptyState>
{:else if list}
  <DataTable label="Libraries" {columns} rows={list}>
    {#snippet cell(l: AdminLibrary, key: string)}
      {#if key === 'library'}
        <span class="two"><span class="t-title-s">{l.name}</span><span class="sub">{kindName(l.kind)}{l.profile === 'anime' ? ', as anime' : ''} · {items(l)}</span></span>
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
    Folders are watched, and walked again when the server starts and each night, so a scan is rarely needed. A folder that is away keeps its
    items, shown as away until it is back.
  </p>
{/if}

{#if editing}
  {#key editing.n}
    <LibraryDialog
      bind:open={dialogOpen}
      library={editing.library}
      names={(list ?? []).filter((l) => l.id !== editing?.library?.id).map((l) => l.name)}
      {animeSettings}
      {token}
      onsaved={saved}
      onanimechanged={(s) => (animeSettings = s.anime_files)}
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

<Dialog open={looked !== null} title="A scan of {looked?.name ?? ''} is held" width={560} onclose={() => (looking = null)}>
  {#if looked}
    <p class="t-body-l">
      {heldLine(looked)} The rest of the library is scanned as ever. Most often a file or a folder was put where it does not belong, and moving
      it back ends this: the next scan then goes through by itself.
    </p>
    <p class="t-label-l held-head">Where <span class="sub">· {heldSince(looked.held)}</span></p>
    <ul class="held">
      {#each looked.held.folders as f (f.root_id + f.path)}<li class="path">{heldFolder(f)}</li>{/each}
    </ul>
    <p class="t-label-l held-head">Such as</p>
    <ul class="held">
      {#each looked.held.examples as x (x.path)}
        {@const e = heldExample(x)}
        <li><span class="t-title-s">{e.title}</span> <span class="sub path">{e.fate}</span></li>
      {/each}
    </ul>
    <p class="t-body-m sub">
      Let through, these items leave the library. They are kept for 30 days, and come back with what everyone watched if their files or folders do.
    </p>
  {/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (looking = null)}>Leave it held</Button>
    <Button variant="danger" {busy} onclick={allow}>Let it through</Button>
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
  .held-head {
    margin: var(--space-4) 0 var(--space-1);
  }
  .held {
    margin: 0;
    padding-left: var(--space-5);
  }
  .held li {
    margin-bottom: var(--space-1);
  }
</style>
