<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's first step: the setup code, and the first person, who
     is an admin (docs/04-api.md, section 3.4; WB1). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError } from '../../lib/api.ts'
  import { thisBrowser } from '../../lib/device.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { server } from '../../lib/server.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { setup } from '../../lib/setup.svelte.ts'

  let code = $state('')
  let name = $state('')
  let password = $state('')
  let again = $state('')
  let errors = $state<{ code?: string; name?: string; password?: string; again?: string }>({})
  let message = $state('')
  let taken = $state(false)
  let busy = $state(false)
  let fields = $state<Record<'code' | 'name' | 'password' | 'again', HTMLInputElement | undefined>>({
    code: undefined,
    name: undefined,
    password: undefined,
    again: undefined,
  })

  function check(): boolean {
    const e: typeof errors = {}
    if (!code.trim()) e.code = 'Enter the setup code.'
    if (!name.trim()) e.name = 'Enter a name.'
    if (password.length < 10) e.password = 'At least 10 characters.'
    else if (again !== password) e.again = 'The two passwords are not the same.'
    errors = e
    const first = (['code', 'name', 'password', 'again'] as const).find((k) => e[k])
    if (first) fields[first]?.focus()
    return !first
  }

  async function submit(ev: SubmitEvent) {
    ev.preventDefault()
    if (busy || !check()) return
    busy = true
    message = ''
    taken = false
    try {
      const signed = await api.setup(code.trim(), name.trim(), password, thisBrowser(server.info?.version ?? ''))
      password = again = code = ''
      // All at once, so that the page goes on to the next step.
      session.add(signed)
      server.setUp()
      setup.pass('')
      here.go('/setup/library')
    } catch (err) {
      if (!(err instanceof ApiError)) {
        message = String(err)
      } else if (err.code === 'wrong_code') {
        errors = { code: "That is not this server's setup code." }
        fields.code?.focus()
      } else if (err.code === 'too_many') {
        message = 'Too many tries. Wait a minute and try again.'
      } else if (err.code === 'weak_password') {
        errors = { password: 'At least 10 characters.' }
        fields.password?.focus()
      } else if (err.code === 'setup_done') {
        taken = true
      } else if (err.code === 'bad_request') {
        errors = { name: 'A name has 1 to 40 characters, and no space at either end.' }
        fields.name?.focus()
      } else if (err.status === 0) {
        message = "Can't reach the server. Check that it is running, then try again."
      } else {
        message = err.message
      }
    } finally {
      busy = false
    }
  }
</script>

<h1 class="t-headline" tabindex="-1">Welcome to Runnel</h1>
<p class="t-body-l ink2">First, make the person who runs this server. They can add people, libraries and devices later.</p>
{#if taken}
  <Banner action="Sign in" onaction={() => server.load()}>Someone has made this server's first person already.</Banner>
{/if}
{#if message}<Banner kind="error">{message}</Banner>{/if}
<form class="form" onsubmit={submit} novalidate>
  <TextField
    label="Setup code"
    bind:value={code}
    bind:input={fields.code}
    autocomplete="off"
    width="420px"
    error={errors.code}
    help="From the server’s log when it first started. The command runnel setup-code prints it again."
  />
  <TextField label="Name" bind:value={name} bind:input={fields.name} autocomplete="username" width="420px" error={errors.name} />
  <TextField
    label="Password"
    type="password"
    bind:value={password}
    bind:input={fields.password}
    autocomplete="new-password"
    width="420px"
    error={errors.password}
    help="At least 10 characters."
  />
  <TextField
    label="Password again"
    type="password"
    bind:value={again}
    bind:input={fields.again}
    autocomplete="new-password"
    width="420px"
    error={errors.again}
  />
  <div><Button variant="primary" type="submit" {busy}>{busy ? 'Making the first person…' : 'Continue'}</Button></div>
</form>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
  }
</style>
