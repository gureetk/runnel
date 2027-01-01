<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Playback, for admins: what the server can encode, with a way to check
     again; the limits it started with; and how long playback took to start
     and what went wrong, from the playback log, each row with its detail
     (docs/04-api.md, section 8.7). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Block from '../../components/Block.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Icon from '../../components/Icon.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Status from '../../components/Status.svelte'
  import { api, ApiError, type Encoders, type PlayRow, type Stats } from '../../lib/api.ts'
  import { n } from '../../lib/admin.ts'
  import { codecName, encoderHow, howPlayed, limits, medians, ms, said, who, wrong } from '../../lib/serveradmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { refresh } from '../../lib/icons.ts'
  import { clock, day } from '../../lib/words.ts'

  let { stats }: { stats: Stats | null } = $props()

  const token = $derived(session.current?.token ?? '')
  let encoders = $state<Encoders | null>(null)
  let encodersProblem = $state('')
  let checking = $state(false)
  let rows = $state<PlayRow[] | null>(null)
  let next = $state<string | null>(null)
  let logProblem = $state('')
  let more = $state(false)
  let chosen = $state<PlayRow | null>(null)
  let detail = $state(false)

  function say(e: unknown): string {
    if (e instanceof ApiError && e.status === 0) return "Can't reach the server. Try again."
    return e instanceof Error ? e.message : String(e)
  }

  $effect(() => {
    if (!token) return
    api.encoders(token).then(
      (r) => (encoders = r),
      (e) => (encodersProblem = say(e)),
    )
    loadLog()
  })

  function loadLog() {
    logProblem = ''
    api.playlog(token).then(
      (r) => {
        rows = r.rows
        next = r.next
      },
      (e) => (logProblem = say(e)),
    )
  }

  async function showMore() {
    if (!next) return
    more = true
    try {
      const r = await api.playlog(token, next)
      rows = [...(rows ?? []), ...r.rows]
      next = r.next
    } catch (e) {
      logProblem = say(e)
    } finally {
      more = false
    }
  }

  async function checkAgain() {
    checking = true
    encodersProblem = ''
    try {
      encoders = await api.checkEncoders(token)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'busy') encodersProblem = 'Something is being re-encoded right now. Check again once it has finished.'
      else encodersProblem = say(e)
    } finally {
      checking = false
    }
  }

  function open(r: PlayRow) {
    chosen = r
    detail = true
  }

  type Enc = Encoders['encoders'][number]
  const encoderColumns = [
    { key: 'target', label: 'Encoding to' },
    { key: 'depth', label: 'Bit depth' },
    { key: 'how', label: 'How' },
    { key: 'result', label: 'Result' },
  ] as const
  const logColumns = [
    { key: 'when', label: 'When' },
    { key: 'who', label: 'Who and on what' },
    { key: 'what', label: 'What' },
    { key: 'how', label: 'How' },
    { key: 'server', label: 'Server', num: true },
    { key: 'player', label: 'Player', num: true },
    { key: 'total', label: 'Total', num: true },
  ] as const

  // The player's own share: from the server's first byte, or from Play when
  // the server sent nothing of its own (a file played as it is).
  const player = (r: PlayRow): number | null =>
    r.client_playing_ms === null ? null : r.server_first_byte_ms === null ? r.client_playing_ms : Math.max(0, r.client_playing_ms - r.server_first_byte_ms)
  const decoder = (r: PlayRow): string =>
    r.decoder ? `${r.decoder}${r.hardware === true ? ', in hardware' : r.hardware === false ? ', in software' : ''}` : 'Not said by the player'
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">Playback</h1>
  <p class="t-body-l ink2">What the server can re-encode, the limits it started with, and how long playback took to start, or why it did not.</p>
</div>

<section aria-labelledby="enc-h">
  <div class="top">
    <h2 class="t-title-m" id="enc-h">What the server can encode</h2>
    <Button variant="text" busy={checking} onclick={checkAgain}>
      {#if !checking}<Icon shape={refresh} size={20} />{/if}{checking ? 'Checking…' : 'Check again'}
    </Button>
  </div>
  {#if encodersProblem}<Banner kind="error">{encodersProblem}</Banner>{/if}
  {#if encoders}
    {#if !encoders.encoders.some((r) => r.works)}
      <Banner>Nothing can be re-encoded here, so devices play only the files they can decode as they are.</Banner>
    {/if}
    <DataTable label="What the server can encode" columns={encoderColumns} rows={encoders.encoders}>
      {#snippet cell(r: Enc, k: string)}
        {#if k === 'target'}{codecName(r.v)}
        {:else if k === 'depth'}{r.depth}-bit
        {:else if k === 'how'}{encoderHow(r)}
        {:else if r.works}<Status kind="ok">Works</Status>
        {:else}
          <Status>Not available</Status>
          {#if r.error}<span class="why">{r.error}</span>{/if}
        {/if}
      {/snippet}
    </DataTable>
    <p class="t-body-m ink2" aria-live="polite">Checked {day(encoders.checked_at)} at {clock(encoders.checked_at)}.</p>
  {:else if !encodersProblem}
    <p class="t-body-m ink2">Asking the server…</p>
  {/if}
</section>

{#if stats}
  <Block title="Limits" note="Set when the server starts, and read from it here.">
    {#each limits(stats.limits) as l (l.label)}
      <SettingRow label={l.label} line={l.line}>
        {#snippet trail()}<span class="value tnum">{l.value}</span>{/snippet}
      </SettingRow>
    {/each}
  </Block>
{/if}

<section aria-labelledby="log-h">
  <div class="top">
    <h2 class="t-title-m" id="log-h">How long playback took to start</h2>
    <Button variant="text" onclick={loadLog}><Icon shape={refresh} size={20} />Read again</Button>
  </div>
  {#if logProblem}<Banner kind="warning">{logProblem}</Banner>{/if}
  {#if rows}
    {#if rows.length}
      <p class="t-body-m ink2">{medians(rows)} Times from Play: the server's first byte, then the player's share, then the total to the first picture.</p>
      <DataTable label="How long playback took to start" columns={logColumns} {rows}>
        {#snippet cell(r: PlayRow, k: string)}
          {#if k === 'when'}<span class="tnum">{day(r.at)}, {clock(r.at)}</span>
          {:else if k === 'who'}{who(r)}
          {:else if k === 'what'}<button class="open" type="button" onclick={() => open(r)}>{r.title ?? 'An item since removed'}</button>
          {:else if k === 'how'}
            {@const w = wrong(r)}
            {#if w?.label}<Status kind={w.tone}>{w.label}</Status>{:else}{howPlayed(r)}{/if}
            {#if w?.why}<span class="why">{w.why}</span>{/if}
          {:else if k === 'server'}<span class="tnum">{ms(r.server_first_byte_ms)}</span>
          {:else if k === 'player'}<span class="tnum">{ms(player(r))}</span>
          {:else}<span class="tnum">{ms(r.client_playing_ms)}</span>
          {/if}
        {/snippet}
      </DataTable>
      {#if next}<div><Button variant="text" busy={more} onclick={showMore}>Show more</Button></div>{/if}
      <p class="t-body-m ink2">The server keeps the last {n(1000)} starts, and the last {n(200)} times something went wrong, which the medians leave out.</p>
    {:else}
      <p class="t-body-m ink2">Nothing has been played yet. Each start is logged once its player reports how long it took, and what goes wrong as it happens.</p>
    {/if}
  {:else if !logProblem}
    <p class="t-body-m ink2">Asking the server…</p>
  {/if}
</section>

<Dialog bind:open={detail} title={chosen?.title ?? 'An item since removed'}>
  {#if chosen}
    {@const w = wrong(chosen)}
    <dl class="detail">
      <dt>When</dt><dd>{day(chosen.at)}, {clock(chosen.at)}</dd>
      <dt>Who and on what</dt><dd>{who(chosen)}{chosen.client && chosen.device ? ` (${chosen.client})` : ''}</dd>
      <dt>How</dt><dd>{chosen.outcome === 'start_failed' || chosen.outcome === 'busy' ? 'It did not play' : howPlayed(chosen)}{chosen.encoder ? `, with ${chosen.encoder}` : ''}</dd>
      {#if w}<dt>What went wrong</dt><dd>{[w.label, w.why].filter(Boolean).join(': ')}</dd>{/if}
      {#each said(chosen) as s, i (i)}<dt>{s.title}</dt><dd class="said">{s.text}</dd>{/each}
      {#if chosen.outcome === 'played'}
        <dt>Warm-up used</dt><dd>{chosen.mode === 'direct' || chosen.mode === 'remux' ? 'None for this way of playing' : chosen.warmed ? 'Yes' : 'No'}</dd>
        <dt>Server's first byte</dt><dd class="tnum">{ms(chosen.server_first_byte_ms)}</dd>
        <dt>Loaded in the player</dt><dd class="tnum">{ms(chosen.client_loaded_ms)}</dd>
        <dt>First picture</dt><dd class="tnum">{ms(chosen.client_playing_ms)}</dd>
        <dt>Decoder</dt><dd>{decoder(chosen)}</dd>
        <dt>Frames dropped</dt><dd class="tnum">{chosen.dropped_frames === null ? 'Not said by the player' : n(chosen.dropped_frames)}</dd>
      {/if}
    </dl>
  {/if}
  {#snippet actions()}<Button variant="text" onclick={() => (detail = false)}>Close</Button>{/snippet}
</Dialog>

<style>
  .head {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    margin-bottom: var(--space-6);
  }
  .head p {
    max-width: 62ch;
  }
  section {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    margin-bottom: 28px;
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .why {
    display: block;
    margin-top: var(--space-1);
    color: var(--ink-2);
    font-size: 13px;
    line-height: 18px;
    overflow-wrap: anywhere;
  }
  .value {
    color: var(--ink);
    font-weight: 600;
    white-space: nowrap;
  }
  .open {
    all: unset;
    cursor: pointer;
    color: var(--primary);
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .open:hover {
    text-decoration: underline;
  }
  .open:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
    border-radius: var(--radius-xs, 4px);
  }
  .detail {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
    margin: 0;
  }
  dt {
    color: var(--ink-2);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .said {
    white-space: pre-line;
    font-size: 13px;
    line-height: 18px;
  }
</style>
