<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Import from Jellyfin, for admins: Jellyfin's address and key, who its
     users are here, the paths it sees the files at, a dry run, its report,
     and then the import (docs/04-api.md, section 8.5;
     docs/06-library-and-metadata.md, section 7). The key stays in this
     page: it is sent to the server, never kept in the browser. -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import MenuChip from '../../components/MenuChip.svelte'
  import StatTile from '../../components/StatTile.svelte'
  import Status from '../../components/Status.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError, type ImportReport, type ImportRequest } from '../../lib/api.ts'
  import { n } from '../../lib/admin.ts'
  import { firstMapping, leftOut, pathProblem, paths, share, statesLine, typeName, users } from '../../lib/importadmin.ts'
  import { day, clock } from '../../lib/words.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { close as closeIcon, plus } from '../../lib/icons.ts'
  import { poll } from '../../lib/poll.ts'

  const token = $derived(session.current?.token ?? '')
  let url = $state('')
  let key = $state('')
  let urlError = $state('')
  let keyError = $state('')
  let finding = $state(false)
  let found = $state<{ version: string; users: { id: string; name: string }[] } | null>(null)
  let mapping = $state<Record<string, string>>({})
  let people = $state<string[]>([])
  let rows = $state<{ from: string; to: string }[]>([{ from: '', to: '' }])
  let problem = $state('')
  let starting = $state(false)
  let report = $state<ImportReport | null>(null)
  // The form as it was for the last dry run seen through to its end here:
  // Import is offered for that form only.
  let triedWith = $state('')

  const request = $derived<Omit<ImportRequest, 'dry_run'>>({ url: url.trim(), api_key: key, users: users(mapping), paths: paths(rows) })
  const form = $derived(JSON.stringify(request))
  const running = $derived(report?.state === 'running')
  const canImport = $derived(!!triedWith && triedWith === form && report?.state === 'done' && report.dry_run)

  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.code === 'bad_key') return 'Jellyfin refused the key.'
      // Of a redirect the server says where it points, which is the address to give.
      if (e.code === 'upstream' && e.message.includes('redirect')) return e.message
      if (e.code === 'upstream') return 'Jellyfin cannot be reached at that address, or answers in a way the server does not read.'
      if (e.code === 'conflict') return 'An import is running already.'
      if (e.status === 0) return "Can't reach the server. Try again."
      return e.message
    }
    return String(e)
  }

  // The last import's report, and while one runs, every 2 s.
  let ticket = 0
  function loadReport() {
    if (!token) return
    const mine = ++ticket
    return api
      .importReport(token)
      .then((r) => {
        if (mine !== ticket) return
        const was = report?.state
        report = r
        if (was === 'running' && r.state === 'done' && r.dry_run && pending) triedWith = pending
        if (r.state !== 'running') pending = ''
      })
      .catch((e) => {
        if (e instanceof ApiError && e.status === 404) report = null
      })
  }
  let pending = ''
  $effect(() => {
    if (!token) return
    loadReport()
    api
      .users(token)
      .then((r) => (people = r.users.map((u) => u.name)))
      .catch(() => {})
  })
  $effect(() => {
    if (!running) return
    return poll(loadReport, 2000)
  })

  async function find() {
    urlError = ''
    keyError = ''
    problem = ''
    if (!/^https?:\/\/[^/\s]+/.test(url.trim())) urlError = 'An address such as http://jellyfin.lan:8096.'
    if (!key.trim()) keyError = "Enter an API key: Jellyfin's Dashboard, API keys."
    if (urlError || keyError) return
    finding = true
    try {
      const r = await api.jellyfinUsers(token, url.trim(), key)
      found = r
      mapping = firstMapping(
        r.users.map((u) => u.name),
        people,
      )
    } catch (e) {
      found = null
      if (e instanceof ApiError && e.code === 'bad_key') keyError = 'Jellyfin refused this key.'
      else problem = say(e)
    } finally {
      finding = false
    }
  }

  const pathErrors = $derived(rows.map(pathProblem))

  // One at a time: a second press would be answered that an import is
  // running already.
  async function start(dry: boolean) {
    if (starting) return
    problem = ''
    if (pathErrors.some(Boolean)) return
    starting = true
    try {
      await api.startImport(token, { ...request, dry_run: dry })
      pending = dry ? form : ''
      if (!dry) triedWith = ''
      report = { ...(report ?? ({} as ImportReport)), state: 'running', dry_run: dry }
      loadReport()
    } catch (e) {
      problem = say(e)
    } finally {
      starting = false
    }
  }

  async function download() {
    try {
      const full = await api.importReport(token, true)
      const blob = new Blob([JSON.stringify(full, null, 2)], { type: 'application/json' })
      const a = document.createElement('a')
      a.href = URL.createObjectURL(blob)
      a.download = `jellyfin-import-${full.dry_run ? 'dry-run' : 'written'}.json`
      a.click()
      setTimeout(() => URL.revokeObjectURL(a.href), 10_000)
    } catch {
      problem = 'The full report could not be read. Try again.'
    }
  }

  const options = $derived([{ value: '', label: "Don't import" }, ...people.map((p) => ({ value: p, label: p }))])
  const missingColumns = [
    { key: 'type', label: 'Kind' },
    { key: 'path', label: "Jellyfin's path" },
    { key: 'reason', label: 'Why' },
  ] as const
  type Missing = ImportReport['missing'][number]
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">Import from Jellyfin</h1>
  <p class="t-body-l">
    Brings over what Jellyfin knows: the TMDB, IMDb and other ids of its films and series, and the day each was added there, and each
    person's played marks, play counts, where they stopped, and their favourite films, series and home videos, which go onto My list. Files
    are joined by their paths. A dry run writes nothing, and the import is safe to repeat: it never undoes a match made by hand, nor a play
    state that is newer here, and what someone took off My list stays off.
  </p>
</div>

<section class="form" aria-labelledby="jf-h">
  <h2 class="t-title-m" id="jf-h">Jellyfin</h2>
  <form class="row" onsubmit={(e) => (e.preventDefault(), find())} novalidate>
    <TextField label="Jellyfin's address" bind:value={url} autocomplete="off" error={urlError} />
    <TextField label="API key" type="password" bind:value={key} autocomplete="off" error={keyError} help="From Jellyfin's Dashboard, API keys. Kept in the server's memory until the import ends, and nowhere else." />
    <Button type="submit" busy={finding}>Find its people</Button>
  </form>

  {#if found}
    <h3 class="t-title-s">People</h3>
    <p class="t-body-m ink2">Jellyfin {found.version} has {n(found.users.length)} {found.users.length === 1 ? 'user' : 'users'}. Whose marks go to whom here:</p>
    <ul class="people">
      {#each found.users as u (u.id)}
        <li>
          <span class="t-body-l">{u.name}</span>
          <MenuChip label="{u.name} here" {options} value={mapping[u.name] ?? ''} text={mapping[u.name] || "Don't import"} onchange={(v) => (mapping = { ...mapping, [u.name]: v })} />
        </li>
      {/each}
    </ul>

    <h3 class="t-title-s">Paths, if Jellyfin sees the files elsewhere</h3>
    <p class="t-body-m ink2">As when Jellyfin runs in a container that mounts the files at /media. The longest that fits is used.</p>
    {#each rows as r, i (i)}
      <div class="pair">
        <TextField label="Jellyfin sees" bind:value={r.from} autocomplete="off" error={pathErrors[i]} />
        <TextField label="Runnel sees" bind:value={r.to} autocomplete="off" />
        <IconButton icon={closeIcon} label="Remove this path" disabled={rows.length === 1 && !r.from && !r.to} onclick={() => (rows = rows.length === 1 ? [{ from: '', to: '' }] : rows.filter((_, j) => j !== i))} />
      </div>
    {/each}
    <div><Button variant="text" onclick={() => (rows = [...rows, { from: '', to: '' }])}><Icon shape={plus} size={18} />Add a path</Button></div>

    {#if problem}<Banner kind="error">{problem}</Banner>{/if}
    <div class="actions">
      <Button variant="primary" busy={starting} disabled={running} onclick={() => start(true)}>Try it: dry run</Button>
      <Button disabled={!canImport || running || starting} onclick={() => start(false)}>Import</Button>
    </div>
    {#if !canImport}<p class="t-body-m ink2">Import is offered once a dry run of this form has been seen.</p>{/if}
  {:else if problem}
    <Banner kind="error">{problem}</Banner>
  {/if}
</section>

{#if report && report.at}
  <section class="report" aria-labelledby="report-h" aria-live="polite">
    <div class="top">
      <h2 class="t-title-m" id="report-h">{report.dry_run ? 'Dry run' : 'Import'} · {day(report.at)}, {clock(report.at)}</h2>
      {#if report.state === 'running'}
        <Status kind="busy">Running</Status>
      {:else if report.state === 'failed'}
        <Status kind="error">Failed</Status>
      {:else}
        <Status kind={report.dry_run ? 'plain' : 'ok'}>{report.dry_run ? 'Nothing written' : 'Written'}</Status>
      {/if}
    </div>
    {#if report.state === 'failed'}
      <Banner kind="error">{report.error ?? 'It failed.'}</Banner>
    {:else if report.state === 'done'}
      <div class="tiles">
        <StatTile label="Joined by path" value={n(report.joined)} line={share(report)} />
        <StatTile label="Not joined" value={n(report.not_joined)} line="{n(report.series_not_joined)} series not joined" />
        <StatTile label={report.dry_run ? 'Matches to write' : 'Matches written'} value={n(report.matches)} line="{n(report.series_joined)} series joined" />
        <StatTile label={report.dry_run ? 'Play states to write' : 'Play states written'} value={n(Object.values(report.states).reduce((a, b) => a + b, 0))} line={statesLine(report.states)} />
        <StatTile label={report.dry_run ? 'Days added to write' : 'Days added written'} value={n(report.added ?? 0)} line="When Jellyfin added them" />
        <StatTile label={report.dry_run ? 'For My list' : 'Put on My list'} value={n(Object.values(report.listed ?? {}).reduce((a, b) => a + b, 0))} line={statesLine(report.listed ?? {})} />
      </div>
      {#if leftOut(report.favorites_left_out)}<p class="t-body-m ink2">{leftOut(report.favorites_left_out)}</p>{/if}
      {#if report.missing.length}
        <h3 class="t-title-s">What did not join</h3>
        <DataTable label="What did not join" columns={missingColumns} rows={report.missing}>
          {#snippet cell(m: Missing, key: string)}
            {#if key === 'type'}{typeName(m.type)}{:else if key === 'path'}<span class="path">{m.path}</span>{:else}<span class="ink2">{m.reason}</span>{/if}
          {/snippet}
        </DataTable>
        {#if report.missing_more}<p class="t-body-m ink2">And {n(report.missing_more)} more, in the full report.</p>{/if}
      {/if}
      <div class="actions">
        {#if report.dry_run && found}<Button variant="primary" disabled={!canImport || starting} onclick={() => start(false)}>Import</Button>{/if}
        <Button variant="text" onclick={download}>Download the full report</Button>
      </div>
    {:else}
      <p class="t-body-m ink2">Reading Jellyfin's films, series, episodes and videos. It waits while something plays.</p>
    {/if}
  </section>
{/if}

<style>
  .head {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    margin-bottom: var(--space-6);
    max-width: 760px;
  }
  h1 {
    margin: 0;
    outline: none;
  }
  h2,
  h3,
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .form,
  .report {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    padding: var(--space-6);
    border-radius: var(--radius-m);
    background: var(--surface-1);
    margin-bottom: var(--space-6);
  }
  .row,
  .pair {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: var(--space-3);
  }
  .row :global(.field),
  .pair :global(.field) {
    flex: 1 1 240px;
  }
  .row > :global(.btn) {
    margin-top: 6px;
  }
  .pair :global(.ibtn) {
    margin-top: 8px;
  }
  .people {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .people li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    max-width: 480px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .top {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    flex-wrap: wrap;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: var(--space-4);
  }
  .path {
    overflow-wrap: anywhere;
  }
</style>
