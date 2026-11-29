<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's fourth step: what the server found it can encode, and a
     way to check again (docs/04-api.md, section 8.7). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Icon from '../../components/Icon.svelte'
  import Status from '../../components/Status.svelte'
  import { api, ApiError, type Encoders } from '../../lib/api.ts'
  import { refresh } from '../../lib/icons.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { setup } from '../../lib/setup.svelte.ts'
  import { clock, day } from '../../lib/words.ts'

  type Row = Encoders['encoders'][number]

  let result = $state<Encoders | null>(null)
  let busy = $state(false)
  let message = $state('')
  const token = $derived(session.current?.token ?? '')

  $effect(() => {
    if (token) api.encoders(token).then((r) => (result = r), (e) => (message = e instanceof Error ? e.message : String(e)))
  })

  const columns = [
    { key: 'target', label: 'Encoding to' },
    { key: 'how', label: 'How' },
    { key: 'result', label: 'Result' },
  ] as const

  const target = (r: Row) => (r.v === 'hevc' ? `HEVC, ${r.depth}-bit` : 'H.264')
  const how = (r: Row) => (r.how === 'software' ? 'Software' : /_vaapi$/.test(r.encoder) ? 'Hardware (VAAPI)' : 'Hardware')

  async function again() {
    busy = true
    message = ''
    try {
      result = await api.checkEncoders(token)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'busy') message = 'Something is being re-encoded right now. Check again once it has finished.'
      else if (err instanceof ApiError && err.status === 0) message = "Can't reach the server. Check that it is running, then try again."
      else message = err instanceof Error ? err.message : String(err)
    } finally {
      busy = false
    }
  }

  function next() {
    setup.pass('encoding')
    here.go('/setup/done')
  }
</script>

<h1 class="t-headline" tabindex="-1">Check encoding</h1>
<p class="t-body-l ink2">
  When a device can’t play a file as it is, the server re-encodes the video. This is what this server can do. Devices that decode a
  file’s format never need it.
</p>
{#if message}<Banner kind="error">{message}</Banner>{/if}
{#if result}
  {#if !result.encoders.some((r) => r.works)}
    <Banner>Nothing can be re-encoded here, so devices play only the files they can decode as they are.</Banner>
  {/if}
  <DataTable label="What this server can encode" {columns} rows={result.encoders}>
    {#snippet cell(r: Row, k: string)}
      {#if k === 'target'}{target(r)}
      {:else if k === 'how'}{how(r)}
      {:else if r.works}<Status kind="ok">Works</Status>
      {:else}
        <Status>Not available</Status>
        {#if r.error}<span class="why">{r.error}</span>{/if}
      {/if}
    {/snippet}
  </DataTable>
  <p class="t-body-m ink2" aria-live="polite">Checked {day(result.checked_at)} at {clock(result.checked_at)}.</p>
{:else if !message}
  <p class="t-body-m ink2">Asking the server…</p>
{/if}
<div class="actions">
  <Button variant="primary" onclick={next}>Continue</Button>
  <Button variant="text" {busy} onclick={again}>
    {#if !busy}<Icon shape={refresh} size={20} />{/if}{busy ? 'Checking…' : 'Check again'}
  </Button>
</div>

<style>
  .why {
    display: block;
    margin-top: var(--space-1);
    color: var(--ink-2);
    font-size: 13px;
    line-height: 18px;
    overflow-wrap: anywhere;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
