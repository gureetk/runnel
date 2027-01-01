<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Overview: what the server is doing now. A scan whose changes are held
     for an admin, a nightly copy of the database that failed, four numbers, what is playing, and the background work,
     read again every 5 s while the page is open; rows keep their places
     (docs/04-api.md, sections 8.2, 8.3 and 8.7). The server's last log
     lines are at the end, read when they are asked for. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import Banner from '../../components/Banner.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Icon from '../../components/Icon.svelte'
  import Progress from '../../components/Progress.svelte'
  import StatTile from '../../components/StatTile.svelte'
  import Status from '../../components/Status.svelte'
  import { api, ApiError, type AdminLibrary, type HeldBuild, type Stats, type UpdateState } from '../../lib/api.ts'
  import { heldLine } from '../../lib/libraryadmin.ts'
  import { here } from '../../lib/location.svelte.ts'
  import HowToUpdate from './HowToUpdate.svelte'
  import { ago, encoders, full, how, mb, n, position, progress, speed, taskLine, taskName, taskState, type Session, type Task } from '../../lib/admin.ts'
  import { session as signedIn } from '../../lib/session.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { refresh } from '../../lib/icons.ts'
  import { poll } from '../../lib/poll.ts'

  let { stats }: { stats: Stats | null } = $props()

  const token = $derived(signedIn.current?.token ?? '')
  let sessions = $state<Session[] | null>(null)
  let work = $state<Task[] | null>(null)
  let libraries = $state<AdminLibrary[]>([])
  let failed = $state(false)
  let scanning = $state(false)
  let stopping = $state<Session | null>(null)
  let busy = $state(false)

  function load() {
    if (!token || document.hidden) return
    return Promise.all([api.sessions(token), api.tasks(token), api.adminLibraries(token)])
      .then(([s, t, l]) => {
        sessions = s.sessions
        work = t.work
        libraries = l.libraries
        failed = false
      })
      .catch(() => (failed = true))
  }
  $effect(() => {
    if (!token) return
    return poll(load, 5000)
  })

  // A newer release, read when the page opens: the server checks once a
  // day (docs/04-api.md, section 8.8).
  let update = $state<UpdateState | null>(null)
  $effect(() => {
    if (token) api.update(token).then((u) => (update = u), () => {})
  })

  // The server's last log lines, read when they are asked for.
  let log = $state<string[] | null>(null)
  let logFailed = $state(false)
  let reading = $state(false)
  async function readLog() {
    reading = true
    try {
      log = (await api.serverLog(token)).lines
      logFailed = false
    } catch {
      logFailed = true
    } finally {
      reading = false
    }
  }

  const libraryName = (id: number) => libraries.find((l) => l.id === id)?.name

  // The libraries whose last scan is held: it would remove or merge more
  // than a few items at once, and waits for an admin on Libraries.
  const held = $derived(libraries.filter((l): l is AdminLibrary & { held: HeldBuild } => l.held !== null))

  // The 02-architecture.md budget for the server under API load: up to 35 MB.
  const budget = 35 * 1_048_576
  const transcoding = $derived(sessions?.filter((s) => s.transcode) ?? [])
  const childMemory = $derived(transcoding.reduce((a, s) => a + (s.transcode?.memory ?? 0), 0))

  // A scan is not a task: the scanner says what it is doing, by library.
  const scans = $derived(libraries.filter((l) => l.scan.state === 'walking' || l.scan.state === 'probing'))
  type Row = { key: string; scan?: AdminLibrary; task?: Task }
  const rows = $derived<Row[]>([
    ...scans.map((l) => ({ key: `scan-${l.id}`, scan: l })),
    ...(work ?? []).map((t) => ({ key: `${t.kind}-${t.library_id}`, task: t })),
  ])

  async function scanAll() {
    scanning = true
    try {
      await api.scan(token)
      snack.show('Every library is being scanned')
      load()
    } catch {
      snack.show('The scan could not be started. Try again.')
    } finally {
      scanning = false
    }
  }

  async function act(t: Task, what: 'cancel' | 'retry') {
    try {
      const r = what === 'cancel' ? await api.cancelTasks(token, t.kind, t.library_id) : await api.retryTasks(token, t.kind, t.library_id)
      snack.show(what === 'cancel' ? `${n(r.count)} ${r.count === 1 ? 'task' : 'tasks'} dropped` : `${n(r.count)} ${r.count === 1 ? 'task' : 'tasks'} queued again`)
      load()
    } catch {
      snack.show('That did not work. Try again.')
    }
  }

  async function stop() {
    const s = stopping
    if (!s) return
    busy = true
    try {
      await api.stopSession(token, s.session)
      snack.show(`${s.user.name}'s playback stopped`)
    } catch (e) {
      snack.show(e instanceof ApiError && e.status === 404 ? 'That playback had ended already.' : 'It could not be stopped. Try again.')
    } finally {
      busy = false
      stopping = null
      load()
    }
  }

  // toEnd shows the newest lines, which are the last, each time the log is
  // read.
  function toEnd(el: HTMLElement, _lines: string[]) {
    const down = () => (el.scrollTop = el.scrollHeight)
    down()
    return { update: down }
  }

  const playColumns = [
    { key: 'who', label: 'Who' },
    { key: 'what', label: 'What' },
    { key: 'how', label: 'How' },
    { key: 'started', label: 'Started in', num: true },
    { key: 'act', label: '' },
  ] as const
  const workColumns = [
    { key: 'name', label: 'Background work' },
    { key: 'state', label: 'State' },
    { key: 'progress', label: 'Progress' },
    { key: 'act', label: '' },
  ] as const
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">Overview</h1>
  <Button busy={scanning} onclick={scanAll}><Icon shape={refresh} size={18} />Scan all libraries</Button>
</div>

{#each held as l (l.id)}
  <div class="banner">
    <Banner action="Look at it" onaction={() => here.go(`/server/libraries?held=${l.id}`)}>{heldLine(l)}</Banner>
  </div>
{/each}
{#if stats?.nightly_copy}
  {@const copy = stats.nightly_copy}
  <div class="banner">
    <Banner>
      The nightly copy of the database failed {ago(copy.failed_at)}.
      {copy.newest_at === null ? 'There is no copy of it.' : `The newest copy was made ${ago(copy.newest_at)}.`}
      The server said: {copy.error}
    </Banner>
  </div>
{/if}
{#if update?.newer && update.newest && update.url}
  <div class="banner">
    <Banner kind="info">
      Runnel {update.newest} is out; this server runs {update.current}.
      <a class="link" href={update.url} target="_blank" rel="noopener noreferrer">What is new</a>. <HowToUpdate install={update.install} current={update.current} newest={update.newest} />
    </Banner>
  </div>
{/if}
{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>What the server is doing could not be read.</Banner></div>
{/if}

<div class="tiles">
  <StatTile
    label="Server memory"
    value={stats ? mb(stats.memory.rss) : '–'}
    unit="MB"
    meter={stats && stats.memory.rss ? { value: stats.memory.rss, max: budget, warn: stats.memory.rss > budget } : undefined}
    line="Budget under load: up to 35 MB"
  />
  <StatTile
    label="Encoding"
    value={stats ? (!stats.limits.slots ? 'None' : stats.limits.slots_auto ? n(stats.in_use.slots) : `${stats.in_use.slots} of ${stats.limits.slots}`) : '–'}
    unit={!stats?.limits.slots ? undefined : stats.limits.slots_auto ? 'running' : stats.limits.slots === 1 ? 'slot' : 'slots'}
    meter={stats?.limits.slots && !stats.limits.slots_auto ? { value: stats.in_use.slots, max: stats.limits.slots, warn: stats.in_use.slots >= stats.limits.slots } : undefined}
    line={!stats
      ? ''
      : !stats.limits.slots
        ? 'This server cannot re-encode'
        : [transcoding.length ? `${encoders(transcoding.map((s) => s.transcode?.encoder ?? ''))} · ${mb(childMemory)} MB` : 'Nothing is being re-encoded', full(stats.in_use.full)]
            .filter(Boolean)
            .join(' · ')}
  />
  <StatTile
    label="Library"
    value={stats ? n(stats.counts.movies + stats.counts.series + stats.counts.videos) : '–'}
    line={stats
      ? [`${n(stats.counts.movies)} films`, `${n(stats.counts.series)} series`, `${n(stats.counts.episodes)} episodes`, stats.counts.videos ? `${n(stats.counts.videos)} videos` : '']
          .filter(Boolean)
          .join(' · ')
      : ''}
  />
  <StatTile label="Database" value={stats ? mb(stats.database.size) : '–'} unit="MB" line={stats ? `Change ${n(stats.database.seq)}` : ''} />
</div>

<section aria-labelledby="playing-h">
  <h2 class="t-title-m" id="playing-h">Playing now</h2>
  {#if sessions?.length}
    <DataTable label="Playing now" columns={playColumns} rows={sessions}>
      {#snippet cell(s: Session, key: string)}
        {#if key === 'who'}
          <span class="two"><span>{s.user.name}</span><span class="sub">{s.device.name}</span></span>
        {:else if key === 'what'}
          <span class="two"><span>{s.item?.title ?? 'Something no longer in the library'}</span>{#if s.position_ms !== null}<span class="sub tnum">At {position(s.position_ms)}{s.state === 'paused' ? ' · paused' : ''}</span>{/if}</span>
        {:else if key === 'how'}
          {@const h = how(s)}
          <span class="two"><Status kind={h.tone}>{h.label}</Status>{#if speed(s)}<span class="sub tnum">{speed(s)}</span>{/if}</span>
        {:else if key === 'started'}
          <span class="tnum">{s.started_in_ms === null ? '–' : `${n(s.started_in_ms)} ms`}</span>
        {:else if s.transcode}
          <Button variant="text" onclick={() => (stopping = s)}>Stop</Button>
        {/if}
      {/snippet}
    </DataTable>
  {:else if sessions}
    <p class="t-body-m none">Nothing is playing.</p>
  {/if}
</section>

<section aria-labelledby="work-h">
  <h2 class="t-title-m" id="work-h">Background work</h2>
  {#if rows.length}
    <DataTable label="Background work" columns={workColumns} {rows}>
      {#snippet cell(r: Row, key: string)}
        {#if r.scan}
          {@const l = r.scan}
          {#if key === 'name'}
            <span class="two"><span>Scan {l.name}</span><span class="sub">{l.scan.state === 'walking' ? 'Going through the folders' : 'Reading what it found'}</span></span>
          {:else if key === 'state'}
            <Status kind="busy">Running</Status>
          {:else if key === 'progress' && l.scan.state === 'probing' && l.scan.total}
            <span class="bar"><Progress value={l.scan.done ?? 0} max={l.scan.total} label="Scan {l.name}" /><span class="sub tnum">{n(l.scan.done ?? 0)} of {n(l.scan.total)} files</span></span>
          {/if}
        {:else if r.task}
          {@const t = r.task}
          {#if key === 'name'}
            <span class="two"><span>{taskName(t, libraryName)}</span><span class="sub">{taskLine(t)}</span></span>
          {:else if key === 'state'}
            <Status kind={taskState(t.state).tone}>{taskState(t.state).label}</Status>
          {:else if key === 'progress'}
            {#if t.state === 'failed'}
              <span class="sub">{t.error ?? `${n(t.failed)} failed`}</span>
            {:else if t.state === 'running' && t.total}
              <span class="bar"><Progress value={t.done} max={t.total} label={taskName(t, libraryName)} /><span class="sub tnum">{progress(t)}</span></span>
            {:else}
              <span class="sub tnum">{progress(t)}</span>
            {/if}
          {:else if t.state === 'failed'}
            <Button variant="text" onclick={() => act(t, 'retry')}>Retry</Button>
          {:else if t.state !== 'running'}
            <Button variant="text" onclick={() => act(t, 'cancel')}>Cancel</Button>
          {/if}
        {/if}
      {/snippet}
    </DataTable>
  {:else if work}
    <p class="t-body-m none">Nothing to do.</p>
  {/if}
</section>

<section aria-labelledby="log-h">
  <div class="top">
    <h2 class="t-title-m" id="log-h">Server log</h2>
    <Button variant="text" busy={reading} onclick={readLog}><Icon shape={refresh} size={20} />{log ? 'Read again' : 'Read it'}</Button>
  </div>
  {#if logFailed}<Banner>The server's log could not be read. Try again.</Banner>{/if}
  {#if log}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -- it scrolls, and the keyboard has to reach it -->
    <pre class="log" tabindex="0" role="region" aria-labelledby="log-h" use:toEnd={log}>{log.join('\n')}</pre>
  {/if}
  <p class="t-body-m none">The last lines the server wrote since it started, the newest at the end: 500 at most, without the requests it answered without an error.</p>
</section>

<Dialog open={stopping !== null} title="Stop {stopping?.user.name ?? ''}'s playback?" onclose={() => (stopping = null)}>
  <p class="t-body-l">{stopping?.item?.title ?? 'It'} stops on {stopping?.device.name ?? 'their device'}. Their player may start it again.</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (stopping = null)}>Cancel</Button>
    <Button variant="danger" {busy} onclick={stop}>Stop</Button>
  {/snippet}
</Dialog>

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
    margin-bottom: var(--space-6);
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: var(--space-4);
    margin-bottom: 28px;
  }
  @media (max-width: 1239px) {
    .tiles {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 599px) {
    .tiles {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  section {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    margin-bottom: 28px;
  }
  h2,
  p {
    margin: 0;
  }
  .two {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }
  .sub {
    color: var(--ink-2);
    font-size: 14px;
    line-height: 20px;
  }
  .bar {
    display: flex;
    flex-direction: column;
    gap: 4px;
    width: 220px;
    max-width: 100%;
  }
  .none {
    color: var(--ink-2);
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .log {
    box-sizing: border-box;
    max-width: 100%;
    max-height: 420px;
    margin: 0;
    padding: var(--space-4);
    overflow: auto;
    border-radius: var(--radius-s);
    background: var(--surface-2);
    color: var(--ink);
    font-family: ui-monospace, 'SF Mono', Menlo, Consolas, monospace;
    font-size: 13px;
    line-height: 18px;
  }
  .log:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .link {
    color: inherit;
    font-weight: 600;
    text-decoration: underline;
  }
  .link:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
    border-radius: var(--radius-xs, 4px);
  }
</style>
