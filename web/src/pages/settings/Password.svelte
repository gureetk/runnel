<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Changing one's own password: the current one and the new one, and a
     switch, on unless turned off, that signs the person's other devices out
     (docs/04-api.md, section 3.5; D62). This browser stays signed in. -->
<script lang="ts">
  import Dialog from '../../components/Dialog.svelte'
  import TextField from '../../components/TextField.svelte'
  import Button from '../../components/Button.svelte'
  import Banner from '../../components/Banner.svelte'
  import Switch from '../../components/Switch.svelte'
  import { api, ApiError } from '../../lib/api.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { tooMany } from '../../lib/words.ts'

  // onchanged is told whether the other devices were signed out.
  let { open = $bindable(false), onchanged }: { open?: boolean; onchanged?: (others: boolean) => void } = $props()

  let current = $state('')
  let next = $state('')
  let others = $state(true)
  let wrong = $state('')
  let weak = $state('')
  let message = $state('')
  let busy = $state(false)
  let currentInput = $state<HTMLInputElement>()
  let nextInput = $state<HTMLInputElement>()

  function reset() {
    current = next = wrong = weak = message = ''
    others = true
    busy = false
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    const token = session.current?.token
    if (busy || !token) return
    wrong = weak = message = ''
    if (next.length < 10) {
      weak = 'At least ten characters'
      nextInput?.focus()
      return
    }
    busy = true
    try {
      const out = others
      await api.changePassword(token, current, next, out)
      open = false
      reset()
      onchanged?.(out)
      snack.show(out ? 'Password changed. Your other devices are signed out.' : 'Password changed. Your devices stay signed in.')
    } catch (err) {
      busy = false
      if (err instanceof ApiError && err.code === 'wrong_login') {
        wrong = 'Wrong password'
        currentInput?.focus()
      } else if (err instanceof ApiError && err.code === 'weak_password') {
        weak = 'At least ten characters'
        nextInput?.focus()
      } else if (err instanceof ApiError && err.code === 'too_many') {
        message = tooMany(err.retryAfter)
      } else {
        message = err instanceof Error ? err.message : String(err)
      }
    }
  }
</script>

<Dialog bind:open title="Change your password" onclose={reset}>
  <form id="password-form" class="form" onsubmit={submit}>
    {#if message}<Banner>{message}</Banner>{/if}
    <TextField label="Current password" type="password" autocomplete="current-password" required bind:value={current} bind:input={currentInput} error={wrong} />
    <TextField label="New password" type="password" autocomplete="new-password" required bind:value={next} bind:input={nextInput} error={weak} help="At least ten characters." />
    <Switch label="Sign out my other devices" bind:on={others}>
      {others ? 'They will need to sign in again. This browser stays signed in.' : 'Every device stays signed in.'}
    </Switch>
  </form>
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Cancel</Button>
    <Button variant="primary" type="submit" {busy} form="password-form">Change password</Button>
  {/snippet}
</Dialog>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    padding-top: var(--space-2);
  }
</style>
