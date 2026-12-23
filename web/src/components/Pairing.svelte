<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Letting a device sign in with the code on its screen (DS3;
     docs/04-api.md, section 3.3): the six boxes of the code, the device
     that waits with it, who it will sign in as, and Approve. The code is
     looked up as soon as it has six characters, so that the device is seen
     before anything is approved. Paste fills all six boxes.

     The device is let in to browse and to watch (D62). Where it signs in
     as an admin, a switch, off unless turned on, lets it manage the server
     too. -->
<script lang="ts">
  import { tick, untrack } from 'svelte'
  import Button from './Button.svelte'
  import Banner from './Banner.svelte'
  import Icon from './Icon.svelte'
  import MenuChip from './MenuChip.svelte'
  import Switch from './Switch.svelte'
  import { api, ApiError, type AdminUser, type Waiting } from '../lib/api.ts'
  import { session } from '../lib/session.svelte.ts'
  import { boxes, cleanCode, codeLength, signedInAs } from '../lib/pairing.ts'
  import { clientName } from '../lib/settings.ts'
  import { check, shows } from '../lib/icons.ts'

  let {
    initial = '',
    page = false,
    oncancel,
    ondone,
  }: {
    // A code from the address, as a QR code gives it.
    initial?: string
    // On the /pair page: full-width buttons, and the end says the page can
    // be closed.
    page?: boolean
    oncancel: () => void
    ondone?: () => void
  } = $props()

  const me = $derived(session.current)
  // The code from the address is where it starts; it is the person's after.
  let code = $state(cleanCode(untrack(() => initial)))
  let waiting = $state<Waiting | null>(null)
  let problem = $state('')
  let expired = $state(false)
  let looking = $state(false)
  let busy = $state(false)
  let done = $state<{ device: string; as: string } | null>(null)
  // Whether the device may manage the server too: asked on purpose, for
  // each device and each person it could sign in as. Another code, or
  // another person, turns it off again.
  let manage = $state(false)
  let users = $state<AdminUser[]>([])
  let as = $state('')
  let input = $state<HTMLInputElement>()
  let focused = $state(false)

  // An admin chooses who the device signs in as; others sign it in as
  // themselves.
  $effect(() => {
    const p = me
    if (!p?.is_admin) return
    api
      .users(p.token)
      .then((r) => (users = r.users))
      .catch(() => (users = []))
  })
  const choices = $derived(users.map((u) => ({ value: String(u.id), label: u.name })))
  const chosen = $derived(as || String(me?.id ?? ''))
  // The person the device will sign in as, and whether they are an admin:
  // only then is there a server for it to manage.
  const target = $derived(users.find((u) => String(u.id) === chosen) ?? me)
  const full = $derived(manage && !!target?.is_admin)

  // Look the code up once it is whole.
  $effect(() => {
    const c = code
    const token = me?.token
    waiting = null
    problem = ''
    expired = false
    manage = false
    if (c.length !== codeLength || !token) return
    looking = true
    api
      .pairing(token, c)
      .then((w) => c === code && (waiting = w))
      .catch((e) => {
        if (c !== code) return
        problem = say(e)
        expired = e instanceof ApiError && e.status === 410
      })
      .finally(() => c === code && (looking = false))
  })

  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.status === 404) return 'No device is waiting with that code.'
      if (e.status === 410) return 'This code has expired. Get a new one on the device.'
      if (e.status === 409) return 'This code was approved already.'
      if (e.code === 'too_many') return 'Too many codes tried. Wait a minute and try again.'
      if (e.status === 0) return "Can't reach the server. Try again."
    }
    return e instanceof Error ? e.message : String(e)
  }

  // Who the device signs in as. What was asked for one person is not
  // carried over to the next.
  function choose(v: string) {
    as = v
    manage = false
  }

  function typed(e: Event) {
    const el = e.currentTarget as HTMLInputElement
    code = cleanCode(el.value)
    el.value = code
  }

  async function approve() {
    const p = me
    const w = waiting
    if (!p || !w || busy) return
    busy = true
    const other = p.is_admin && Number(chosen) !== p.id ? Number(chosen) : undefined
    const name = target?.name ?? p.name
    const admin = !!target?.is_admin
    const all = full
    try {
      await api.approve(p.token, w.code, other, all)
      done = { device: w.device.name, as: signedInAs(name, admin, all) }
      ondone?.()
      await tick()
      document.querySelector<HTMLElement>('[data-done]')?.focus()
    } catch (e) {
      problem = say(e)
      expired = e instanceof ApiError && e.status === 410
      waiting = null
    } finally {
      busy = false
    }
  }

  // Without a code from the address, the boxes take the focus at once.
  $effect(() => {
    if (!initial && input) input.focus()
  })

  function again() {
    done = null
    code = ''
    queueMicrotask(() => input?.focus())
  }
</script>

{#if done}
  <div class="done">
    <span class="tick" aria-hidden="true"><Icon shape={check} /></span>
    <!-- On its own page it is the page's heading: the one above has gone. -->
    <svelte:element this={page ? 'h1' : 'h2'} class="t-headline" tabindex="-1" data-done>{done.device} is signed in</svelte:element>
    <p class="t-body-l ink2">{done.as}{page ? ' You can close this page.' : ''}</p>
    {#if !page}<Button onclick={again}>Let another device sign in</Button>{/if}
  </div>
{:else}
  <div class="pairing" class:page>
    <label class="code" class:expired class:focused>
      <span class="sr">Pairing code</span>
      <input
        bind:this={input}
        value={code}
        oninput={typed}
        onfocus={() => (focused = true)}
        onblur={() => (focused = false)}
        autocomplete="one-time-code"
        autocapitalize="characters"
        spellcheck="false"
        inputmode="text"
        maxlength="20"
        aria-describedby={problem ? 'pair-problem' : undefined}
      />
      {#each boxes(code) as c, i (i)}
        <span class="box" class:current={focused && i === Math.min(code.length, codeLength - 1)} aria-hidden="true">{c}</span>
      {/each}
    </label>

    {#if problem}
      <div id="pair-problem"><Banner kind="error">{problem}</Banner></div>
    {:else if waiting}
      <div class="device">
        <Icon shape={shows} />
        <span class="who">
          <span class="t-title-s">{waiting.device.name}</span>
          <span class="t-body-m ink2">{clientName(waiting.device.client)}</span>
        </span>
      </div>
      <div class="as">
        <span class="t-body-m">Will sign in as</span>
        {#if me?.is_admin && choices.length > 1}
          <MenuChip label="Will sign in as" options={choices} value={chosen} text={choices.find((c) => c.value === chosen)?.label ?? me.name} onchange={choose} />
        {:else}
          <span class="t-body-m name">{me?.name}</span>
        {/if}
      </div>
      {#if target?.is_admin}
        <Switch label="This device may manage the server" flush bind:on={manage}>
          {manage
            ? `It can do everything ${target.name} can: people, libraries and settings too.`
            : `It browses and plays as ${target.name}, and cannot manage the server.`}
        </Switch>
      {/if}
    {/if}

    <div class="actions">
      <Button variant="text" onclick={oncancel}>Cancel</Button>
      <Button variant="primary" block={page} disabled={!waiting || looking} {busy} onclick={approve}>Approve</Button>
    </div>
  </div>
{/if}

<style>
  .pairing {
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
  }
  .code {
    position: relative;
    display: flex;
    gap: var(--space-3);
    width: max-content;
    max-width: 100%;
    cursor: text;
  }
  .code input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    opacity: 0;
    border: 0;
    font-size: 16px;
    caret-color: transparent;
  }
  .box {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 48px;
    height: 60px;
    border-radius: var(--radius-s);
    background: var(--surface-2);
    box-shadow: inset 0 0 0 1px var(--outline);
    font-size: 30px;
    line-height: 38px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--ink);
  }
  .box.current {
    box-shadow: inset 0 0 0 2px var(--primary);
  }
  .code.focused {
    outline: none;
  }
  .code:has(input:focus-visible) .box.current {
    box-shadow: inset 0 0 0 2px var(--primary), 0 0 0 var(--focus-web-gap) var(--bg), 0 0 0 calc(var(--focus-web-gap) + var(--focus-web)) var(--focus);
  }
  .code.expired .box {
    opacity: var(--state-disabled);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .device {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    padding: var(--space-4);
    border-radius: var(--radius-s);
    background: var(--surface-2);
    color: var(--ink);
  }
  .who {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .as {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
  }
  .name {
    font-weight: 500;
  }
  .actions {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-2);
  }
  .page .actions {
    flex-direction: column-reverse;
    align-items: stretch;
  }
  .done {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: var(--space-4);
  }
  .done :global([data-done]) {
    margin: 0;
    outline: none;
  }
  .done p {
    margin: 0;
  }
  .tick {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 56px;
    height: 56px;
    border-radius: 50%;
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  @media (max-width: 380px) {
    .code {
      gap: var(--space-2);
    }
    .box {
      width: 42px;
    }
  }
</style>
