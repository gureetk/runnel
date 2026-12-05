<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Account: the person's name, password and role, the devices they are
     signed in on with a way to sign each out, then switching person and
     signing out of this browser (docs/04-api.md, section 3.5). -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Button from '../../components/Button.svelte'
  import Banner from '../../components/Banner.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Icon from '../../components/Icon.svelte'
  import Password from './Password.svelte'
  import { api, ApiError, type MyDevice } from '../../lib/api.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { deviceLine, lastUsed, shortDate } from '../../lib/settings.ts'
  import { person as personIcon, plus } from '../../lib/icons.ts'

  const me = $derived(session.current)
  let hasPassword = $state<boolean | null>(null)
  let devices = $state<MyDevice[] | null>(null)
  let failed = $state(false)
  let changing = $state(false)
  let leaving = $state<MyDevice | null>(null)
  let busy = $state(false)

  function load() {
    const token = me?.token
    if (!token) return
    failed = false
    api.me(token).then((r) => (hasPassword = r.user.has_password)).catch(() => (failed = true))
    api.myDevices(token).then((r) => (devices = r.devices)).catch(() => (failed = true))
  }
  $effect(load)

  const columns = [
    { key: 'device', label: 'Device' },
    { key: 'signed', label: 'Signed in' },
    { key: 'used', label: 'Last used' },
    { key: 'act', label: '' },
  ] as const

  async function signOutDevice() {
    const d = leaving
    if (!d || !me) return
    busy = true
    try {
      await api.signOutDevice(me.token, d.id)
    } catch (e) {
      // A device signed out already is gone all the same.
      if (!(e instanceof ApiError && e.status === 404)) {
        busy = false
        leaving = null
        snack.show(`${d.name} could not be signed out. Try again.`)
        return
      }
    }
    busy = false
    leaving = null
    devices = devices?.filter((x) => x.id !== d.id) ?? null
    snack.show(`${d.name} is signed out`)
  }

  async function signOutHere() {
    if (!me) return
    await session.signOut(me.id)
    here.go(session.people.length ? '/who' : '/sign-in', { replace: true })
  }
</script>

{#if me}
  {#if failed}
    <div class="banner"><Banner action="Try again" onaction={load}>Your account could not be loaded.</Banner></div>
  {/if}

  <Block title={me.name}>
    <SettingRow label="Name">
      {#snippet trail()}{me.name}{/snippet}
    </SettingRow>
    {#if hasPassword === false}
      <SettingRow label="Password" line="You sign in with a code from another device. An admin can set a password." />
    {:else}
      <SettingRow label="Password">
        {#snippet trail()}<Button variant="text" disabled={hasPassword === null} onclick={() => (changing = true)}>Change</Button>{/snippet}
      </SettingRow>
    {/if}
    <SettingRow label="Role">
      {#snippet trail()}{me.is_admin ? 'Admin' : 'Person'}{/snippet}
    </SettingRow>
  </Block>

  <section class="devices" aria-labelledby="devices-h">
    <h2 class="t-title-m" id="devices-h">Your devices</h2>
    {#if devices}
      <DataTable label="Your devices" {columns} rows={devices}>
        {#snippet cell(d: MyDevice, key: string)}
          {#if key === 'device'}
            <span class="dev">
              <span>{d.current ? 'This browser' : d.name}</span>
              <span class="t-body-m ink2">{d.current ? d.name : deviceLine(d.client, d.scope, me.is_admin)}</span>
            </span>
          {:else if key === 'signed'}{shortDate(d.signed_in_at)}
          {:else if key === 'used'}{d.current ? 'Now' : lastUsed(d.last_used_at)}
          {:else if !d.current}
            <Button variant="text" onclick={() => (leaving = d)}>Sign out</Button>
          {/if}
        {/snippet}
      </DataTable>
    {/if}
  </section>

  <div class="leave">
    {#if session.people.length > 1}
      <Button
        onclick={() => {
          session.choose(null)
          here.go('/who')
        }}><Icon shape={personIcon} size={18} />Switch person</Button
      >
    {:else}
      <Button onclick={() => here.go('/sign-in?add=1')}><Icon shape={plus} size={18} />Add person</Button>
    {/if}
    <Button variant="danger" onclick={signOutHere}>Sign out of this browser</Button>
  </div>

  <Password bind:open={changing} onchanged={(others) => others && load()} />

  <Dialog open={leaving !== null} title="Sign out {leaving?.name ?? ''}?" onclose={() => (leaving = null)}>
    <p class="t-body-l">It will need to sign in again, with a password or a code from another device.</p>
    {#snippet actions()}
      <Button variant="text" onclick={() => (leaving = null)}>Cancel</Button>
      <Button variant="primary" {busy} onclick={signOutDevice}>Sign out</Button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .banner {
    margin-bottom: var(--space-6);
  }
  .devices h2 {
    margin: 0 0 var(--space-3);
  }
  .dev {
    display: flex;
    flex-direction: column;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .leave {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: 28px;
  }
  p {
    margin: 0;
  }
</style>
