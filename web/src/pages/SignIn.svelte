<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Sign in: name and password, for the server that served the page. -->
<script lang="ts">
  import Button from '../components/Button.svelte'
  import TextField from '../components/TextField.svelte'
  import { api, ApiError, type ServerInfo, type SignedIn } from '../lib/api.ts'
  import { deviceID, deviceName } from '../lib/device.ts'
  import { theme } from '../lib/theme.svelte.ts'
  import lockupLagoon from '../brand/runnel-lockup-lagoon.svg'
  import lockupPaper from '../brand/runnel-lockup-paper.svg'

  let { server, onsignedin }: { server: ServerInfo; onsignedin: (s: SignedIn) => void } = $props()

  let name = $state('')
  let password = $state('')
  let busy = $state(false)
  let wrong = $state(false)
  let message = $state('')
  let passwordInput = $state<HTMLInputElement>()

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    if (busy) return
    busy = true
    wrong = false
    message = ''
    try {
      const signed = await api.login(name.trim(), password, {
        id: deviceID(),
        name: deviceName(navigator.userAgent),
        client: `runnel-web/${server.version}`,
      })
      password = ''
      onsignedin(signed)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'wrong_login') {
        wrong = true
        passwordInput?.focus()
      } else if (err instanceof ApiError && err.code === 'too_many') {
        message = 'Too many tries. Wait a minute and try again.'
      } else if (err instanceof ApiError && err.status === 0) {
        message = "Can't reach the server. Check that it is running, then try again."
      } else {
        message = err instanceof Error ? err.message : String(err)
      }
    } finally {
      busy = false
    }
  }
</script>

<main class="page">
  <form class="card" onsubmit={submit} novalidate>
    <img class="lockup" src={theme.current === 'paper' ? lockupPaper : lockupLagoon} alt="Runnel" height="40" />
    <h1 class="t-headline">Sign in to {server.name}</h1>
    {#if message}<p class="banner t-body-m" role="alert">{message}</p>{/if}
    <TextField label="Name" bind:value={name} autocomplete="username" required />
    <TextField
      label="Password"
      type="password"
      bind:value={password}
      bind:input={passwordInput}
      autocomplete="current-password"
      required
      error={wrong ? 'Wrong name or password' : ''}
    />
    <Button variant="primary" type="submit" block {busy}>{busy ? 'Signing in…' : 'Sign in'}</Button>
    <p class="t-body-m ink2 note">Forgotten your password? An admin can set a new one.</p>
  </form>
</main>

<style>
  .page {
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 100vh;
    padding: var(--space-4);
  }
  .card {
    width: min(400px, 100%);
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
    padding: 40px;
    border-radius: var(--radius-l);
    box-shadow: inset 0 0 0 1px var(--outline-2);
  }
  .lockup {
    height: 40px;
    width: auto;
    align-self: flex-start;
  }
  h1 {
    margin-top: var(--space-3);
    overflow-wrap: anywhere;
  }
  .banner {
    padding: 12px 16px;
    border-radius: var(--radius-s);
    background: var(--error-c);
    color: var(--on-error-c);
  }
  .note {
    text-align: center;
  }
  @media (max-width: 599px) {
    .page {
      align-items: flex-start;
      padding-top: var(--space-10);
    }
    .card {
      padding: var(--space-6) var(--space-4);
      box-shadow: none;
    }
  }
</style>
