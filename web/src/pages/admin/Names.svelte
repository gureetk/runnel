<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- How names were read: a library's files counted by how their names were
     read, and the files to look at, so that no shell is needed for
     `runnel report` (docs/04-api.md, section 8.2: the parse report;
     docs/06-library-and-metadata.md, section 4). What is listed is in the
     address (`show`). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Icon from '../../components/Icon.svelte'
  import MenuChip from '../../components/MenuChip.svelte'
  import Status from '../../components/Status.svelte'
  import { api, ApiError, type ParseReport } from '../../lib/api.ts'
  import { n } from '../../lib/admin.ts'
  import { className, classes, classTone, kindName, readAs, showQuery } from '../../lib/libraryadmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { pageName } from '../../lib/title.svelte.ts'
  import { back } from '../../lib/icons.ts'

  let { id }: { id: number } = $props()

  const token = $derived(session.current?.token ?? '')
  const show = $derived(here.query.get('show') ?? '')
  let report = $state<ParseReport | null>(null)
  let failed = $state(false)
  let limit = $state(500)
  let attempt = $state(0)
  const current = $derived(show === 'noted' || show === 'all' || classes.some((c) => c.key === show) ? show : '')

  $effect(() => {
    const t = token
    const q = showQuery(show)
    void attempt
    if (!t) return
    failed = false
    limit = 500
    // An answer that comes after another filter was chosen is dropped.
    let stale = false
    api
      .parseReport(t, id, q)
      .then((r) => !stale && (report = r))
      .catch((e) => {
        if (stale) return
        // A library that is not there is said as such, not as a failure.
        if (e instanceof ApiError && e.status === 404) report = { libraries: [], files: [], unreadable: [] }
        else failed = true
      })
    return () => (stale = true)
  })

  const lib = $derived(report?.libraries.find((l) => l.id === id))
  $effect(() => {
    pageName.text = lib ? `How names were read · ${lib.name}` : 'How names were read'
  })

  const options = $derived([
    { value: '', label: 'To look at' },
    { value: 'noted', label: `With a note · ${n(lib?.noted ?? 0)}` },
    { value: 'all', label: `Every file · ${n(lib?.files ?? 0)}` },
    ...classes.map((c) => ({ value: c.key as string, label: `${c.name} · ${n(lib?.counts[c.key] ?? 0)}` })),
  ])

  function choose(v: string) {
    const q = new URLSearchParams(here.query)
    if (v) q.set('show', v)
    else q.delete('show')
    const s = q.toString()
    here.go(`${here.path}${s ? `?${s}` : ''}`, { replace: true })
  }

  const fileColumns = [
    { key: 'path', label: 'File' },
    { key: 'read', label: 'Read as' },
    { key: 'class', label: 'How' },
    { key: 'note', label: 'Note' },
  ] as const
  const unreadableColumns = [
    { key: 'path', label: 'File' },
    { key: 'error', label: 'What ffprobe said' },
  ] as const
  type File = ParseReport['files'][number]
  type Unreadable = ParseReport['unreadable'][number]
</script>

<div class="head">
  <Button variant="text" onclick={() => here.go('/server/libraries')}><Icon shape={back} size={18} />Libraries</Button>
  <h1 class="t-headline" tabindex="-1">How names were read</h1>
  {#if lib}<p class="t-body-l ink2">{lib.name} · {kindName(lib.kind)} · {n(lib.files)} {lib.files === 1 ? 'file' : 'files'}</p>{/if}
</div>

{#if failed}
  <Banner action="Try again" onaction={() => attempt++}>How the names were read could not be loaded.</Banner>
{:else if report && !lib}
  <p class="t-body-l">There is no library with this address. It may have been removed.</p>
{:else if report && lib}
  <section aria-labelledby="counts-h">
    <h2 class="t-title-m" id="counts-h">By how they were read</h2>
    <ul class="counts">
      {#each classes as c (c.key)}
        <li>
          <span class="t-title-s tnum">{n(lib.counts[c.key] ?? 0)}</span>
          <span class="two"><span class="t-body-m">{c.name}</span><span class="t-body-m ink2">{c.line}</span></span>
        </li>
      {/each}
      <li>
        <span class="t-title-s tnum">{n(lib.noted)}</span>
        <span class="two"><span class="t-body-m">With a note</span><span class="t-body-m ink2">Several files make one item, or a folder is not a season folder</span></span>
      </li>
      <li>
        <span class="t-title-s tnum">{n(lib.unreadable)}</span>
        <span class="two"><span class="t-body-m">Unreadable</span><span class="t-body-m ink2">ffprobe could not read the file</span></span>
      </li>
    </ul>
  </section>

  <section aria-labelledby="files-h">
    <div class="bar">
      <h2 class="t-title-m" id="files-h">Files</h2>
      <MenuChip label="Show" {options} value={current} text={options.find((o) => o.value === current)?.label ?? 'To look at'} onchange={choose} />
    </div>
    {#if report.files.length}
      <DataTable label="Files" columns={fileColumns} rows={report.files.slice(0, limit)}>
        {#snippet cell(f: File, key: string)}
          {#if key === 'path'}
            <span class="path">{f.path}</span>
          {:else if key === 'read'}
            {readAs(f)}
          {:else if key === 'class'}
            <Status kind={classTone(f.class)}>{className(f.class)}</Status>
          {:else}
            <span class="ink2">{f.note ?? ''}</span>
          {/if}
        {/snippet}
      </DataTable>
      {#if report.files.length > limit}
        <div class="more">
          <span class="t-body-m ink2">{n(limit)} of {n(report.files.length)} shown</span>
          <Button onclick={() => (limit += 500)}>Show more</Button>
        </div>
      {/if}
    {:else}
      <p class="t-body-m none">{current ? 'No file here.' : 'Nothing to look at: no name was guessed, left without a number or without a title, and none has a note.'}</p>
    {/if}
  </section>

  {#if report.unreadable.length}
    <section aria-labelledby="unreadable-h">
      <h2 class="t-title-m" id="unreadable-h">Unreadable</h2>
      <DataTable label="Unreadable" columns={unreadableColumns} rows={report.unreadable}>
        {#snippet cell(u: Unreadable, key: string)}
          {#if key === 'path'}<span class="path">{u.path}</span>{:else}<span class="ink2">{u.error}</span>{/if}
        {/snippet}
      </DataTable>
    </section>
  {/if}
{/if}

<style>
  .head {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: var(--space-2);
    margin-bottom: 28px;
  }
  .head :global(.btn) {
    margin-left: calc(-1 * var(--space-3));
  }
  h1 {
    margin: 0;
    outline: none;
  }
  .head p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  section {
    margin-bottom: var(--space-8);
  }
  h2 {
    margin: 0 0 var(--space-3);
  }
  .counts {
    list-style: none;
    margin: 0;
    padding: var(--space-2) 0;
    border-radius: var(--radius-m);
    background: var(--surface-1);
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  }
  .counts li {
    display: grid;
    grid-template-columns: 64px minmax(0, 1fr);
    align-items: baseline;
    gap: var(--space-3);
    padding: var(--space-2) var(--space-4);
  }
  .counts .tnum {
    text-align: right;
  }
  .two {
    display: flex;
    flex-direction: column;
  }
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin-bottom: var(--space-3);
  }
  .bar h2 {
    margin: 0;
  }
  .path {
    overflow-wrap: anywhere;
  }
  .more {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    margin-top: var(--space-3);
  }
  .none {
    color: var(--ink-2);
  }
</style>
