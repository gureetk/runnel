<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's third step: TMDB's key, checked as soon as it is
     entered (docs/04-api.md, section 8.1; A8). The key is sent to the server
     once and never kept here. -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Icon from '../../components/Icon.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError } from '../../lib/api.ts'
  import { check as checkIcon } from '../../lib/icons.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { setup } from '../../lib/setup.svelte.ts'
  import { day } from '../../lib/words.ts'

  let value = $state('')
  let error = $state('')
  let message = $state('')
  let busy = $state(false)
  let works = $state(false)
  let changing = $state(false)
  let field = $state<HTMLInputElement>()
  let tried = ''

  const token = $derived(session.current?.token ?? '')
  const key = $derived(setup.settings?.tmdb_key)
  const editing = $derived(!key?.locked && (!key?.set || changing))

  // What is set, in words: "Ends in c41f · checked today".
  const summary = $derived.by(() => {
    if (!key?.set) return ''
    const which = key.hint ? `Ends in ${key.hint}` : 'A key is set'
    if (key.checked_at === null) return `${which} · not checked yet`
    return key.ok === false ? `${which} · TMDB refused it when asked ${day(key.checked_at)}` : `${which} · checked ${day(key.checked_at)}`
  })

  // send checks the key with TMDB, through the server, which keeps it only
  // when TMDB takes it. A key TMDB refused is not sent again, and a check
  // under way is waited for.
  let pending: Promise<boolean> | null = null
  function send(): Promise<boolean> {
    const k = value.trim()
    if (pending) return pending
    if (!k || k === tried) return Promise.resolve(false)
    pending = checkKey(k).finally(() => (pending = null))
    return pending
  }

  async function checkKey(k: string): Promise<boolean> {
    busy = true
    error = ''
    message = ''
    works = false
    tried = k
    try {
      setup.settings = await api.changeSettings(token, { tmdb_key: k })
      value = ''
      tried = ''
      works = true
      changing = false
      return true
    } catch (err) {
      tried = err instanceof ApiError && err.code === 'bad_key' ? k : ''
      if (err instanceof ApiError && err.code === 'bad_key') error = "TMDB didn't accept this key."
      else if (err instanceof ApiError && err.code === 'upstream') error = 'TMDB could not be reached. Try again.'
      else if (err instanceof ApiError && err.code === 'locked') await setup.load(token).catch(() => {})
      else if (err instanceof ApiError && err.status === 0) message = "Can't reach the server. Check that it is running, then try again."
      else message = err instanceof Error ? err.message : String(err)
      field?.focus()
      return false
    } finally {
      busy = false
    }
  }

  async function remove() {
    busy = true
    message = ''
    try {
      setup.settings = await api.changeSettings(token, { tmdb_key: null })
      works = false
    } catch (err) {
      message = err instanceof Error ? err.message : String(err)
    } finally {
      busy = false
    }
  }

  async function next() {
    if (editing && value.trim() && !(await send())) return
    setup.pass('key')
    here.go('/setup/encoding')
  }

  function skip() {
    setup.pass('key')
    here.go('/setup/encoding')
  }
</script>

<h1 class="t-headline" tabindex="-1">Metadata key</h1>
<p class="t-body-l ink2">
  Titles, overviews and artwork come from TMDB. It needs a free key of your own: make an account at themoviedb.org, then ask for an
  API key in its settings.
</p>
{#if message}<Banner kind="error">{message}</Banner>{/if}
{#if key?.set}
  <div class="set">
    <p class="t-body-l" class:refused={key.ok === false}>{summary}</p>
    {#if key.locked}
      <p class="t-body-m ink2">Set by the server's environment.</p>
    {:else if !changing}
      <div class="actions">
        <Button variant="text" onclick={() => (changing = true)}>Change</Button>
        <Button variant="text" disabled={busy} onclick={remove}>Remove</Button>
      </div>
    {/if}
  </div>
{/if}
{#if editing}
  <form
    class="form"
    novalidate
    onsubmit={(e) => {
      e.preventDefault()
      send()
    }}
  >
    <TextField
      label="TMDB API key"
      type="password"
      bind:value
      bind:input={field}
      autocomplete="off"
      width="520px"
      {error}
      help="Its API key or its API read access token, either as TMDB's settings show it."
      onchange={() => send()}
      onpaste={() => setTimeout(send)}
    />
  </form>
{/if}
{#if busy && editing}
  <p class="t-body-m ink2 state" role="status"><span class="spin" aria-hidden="true"></span>Checking it with TMDB…</p>
{:else if works}
  <p class="t-body-m works state" role="status"><Icon shape={checkIcon} size={20} />The key works.</p>
{/if}
<div class="actions">
  <Button variant="primary" busy={busy && !editing} onclick={next}>Continue</Button>
  {#if !key?.set}<Button variant="text" onclick={skip}>Skip: show titles from file names</Button>{/if}
  {#if changing}<Button variant="text" onclick={() => ((changing = false), (value = ''), (error = ''))}>Keep the key that is set</Button>{/if}
</div>

<style>
  .set {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .refused {
    color: var(--error);
  }
  .form {
    display: flex;
    flex-direction: column;
  }
  .state {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .works {
    color: var(--primary);
  }
  .spin {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    border: 2px solid currentColor;
    border-right-color: transparent;
    animation: spin 0.8s linear infinite;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
