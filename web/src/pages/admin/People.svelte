<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- People and devices, for admins: everyone on the server, every
     signed-in device, and the devices waiting with a pairing code, read
     again every 5 s; add a person, rename, a new password, make admin or
     person, remove; sign a device out; let a device sign in
     (docs/04-api.md, section 8.6; docs/18-web-interface.md, section 5). -->
<script lang="ts">
  import Avatar from '../../components/Avatar.svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import DataTable from '../../components/DataTable.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import Menu, { type MenuItem } from '../../components/Menu.svelte'
  import Pairing from '../../components/Pairing.svelte'
  import Switch from '../../components/Switch.svelte'
  import TextField from '../../components/TextField.svelte'
  import LibraryPicker from './LibraryPicker.svelte'
  import { api, ApiError, type AdminDevice, type AdminLibrary, type AdminUser, type Pairing as Waiting } from '../../lib/api.ts'
  import { devices as deviceCount, lastAdmin, libraryAccess, libraryPayload, role, waiting } from '../../lib/peopleadmin.ts'
  import { deviceLine, lastUsed, shortDate } from '../../lib/settings.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { more as moreIcon, pair as pairIcon, plus } from '../../lib/icons.ts'
  import { poll } from '../../lib/poll.ts'

  const me = $derived(session.current)
  const token = $derived(me?.token ?? '')
  let users = $state<AdminUser[] | null>(null)
  let signedIn = $state<AdminDevice[] | null>(null)
  let pairings = $state<Waiting[]>([])
  let allLibraries = $state<AdminLibrary[]>([])
  let failed = $state(false)
  // Who is an admin: a device of theirs with a full token can manage the
  // server, and its line says so.
  const admins = $derived(new Set((users ?? []).filter((u) => u.is_admin).map((u) => u.id)))
  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)

  function load() {
    if (!token || document.hidden) return
    return Promise.all([api.users(token), api.tokens(token), api.pairings(token), api.adminLibraries(token)])
      .then(([u, d, p, l]) => {
        users = u.users
        signedIn = d.devices
        pairings = p.pairings
        allLibraries = l.libraries
        failed = false
      })
      .catch(() => (failed = true))
  }
  $effect(() => {
    if (!token) return
    return poll(load, 5000)
  })

  // What can go wrong when a person is changed, in words.
  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.code === 'last_admin') return 'The server needs an admin: make someone else one first.'
      if (e.code === 'conflict') return 'Someone has that name already.'
      if (e.code === 'weak_password') return 'A password has at least 10 characters.'
      if (e.status === 404) return 'They were removed meanwhile.'
      if (e.status === 0) return "Can't reach the server. Try again."
      if (e.code === 'bad_request' && /library/i.test(e.message)) return 'A library in the list was removed meanwhile.'
      if (e.code === 'bad_request') return 'A name has 1 to 40 characters, and no space at either end.'
      return e.message
    }
    return String(e)
  }

  // Add a person.
  let adding = $state(false)
  let newName = $state('')
  let newPassword = $state('')
  let newAdmin = $state(false)
  let newAllLibraries = $state(true)
  let newChosenLibraries = $state<number[]>([])
  let addError = $state('')
  let busy = $state(false)
  function openAdd() {
    newName = ''
    newPassword = ''
    newAdmin = false
    newAllLibraries = true
    newChosenLibraries = allLibraries.map((l) => l.id)
    addError = ''
    adding = true
  }
  async function add() {
    if (busy) return
    addError = ''
    const name = newName.trim()
    if (!name) return (addError = 'Enter a name.')
    if (newPassword && newPassword.length < 10) return (addError = 'A password has at least 10 characters.')
    busy = true
    try {
      await api.addUser(token, {
        name,
        password: newPassword || undefined,
        is_admin: newAdmin,
        libraries: newAdmin || newAllLibraries ? undefined : libraryPayload(false, newChosenLibraries),
      })
      adding = false
      snack.show(newPassword ? `${name} added` : `${name} added: they sign in by pairing`)
      load()
    } catch (e) {
      addError = say(e)
    } finally {
      busy = false
    }
  }

  // Rename, set a new password, and choose libraries.
  let renaming = $state<AdminUser | null>(null)
  let rename = $state('')
  let renameError = $state('')
  let passwording = $state<AdminUser | null>(null)
  let password = $state('')
  let passwordError = $state('')
  let choosingLibraries = $state<AdminUser | null>(null)
  let editAllLibraries = $state(true)
  let editChosenLibraries = $state<number[]>([])
  let librariesError = $state('')
  async function change(
    u: AdminUser,
    c: { name?: string; password?: string | null; is_admin?: boolean; libraries?: number[] | null },
    done: string,
    undo?: () => void,
  ) {
    busy = true
    try {
      const after = await api.changeUser(token, u.id, c)
      session.update(u.id, { name: after.name, is_admin: after.is_admin })
      snack.show(done, undo ? { label: 'Undo', run: undo } : undefined)
      load()
      return ''
    } catch (e) {
      return say(e)
    } finally {
      busy = false
    }
  }
  async function saveName() {
    const u = renaming
    if (!u || busy) return
    const name = rename.trim()
    if (!name) return (renameError = 'Enter a name.')
    renameError = await change(u, { name }, `${u.name} is ${name} now`)
    if (!renameError) renaming = null
  }
  async function savePassword(take = false) {
    const u = passwording
    if (!u || busy) return
    if (!take && password.length < 10) return (passwordError = 'A password has at least 10 characters.')
    passwordError = await change(u, { password: take ? null : password }, take ? `${u.name} signs in by pairing only now` : `${u.name} has a new password`)
    if (!passwordError) passwording = null
  }
  function openLibraries(u: AdminUser) {
    editAllLibraries = u.libraries === null
    editChosenLibraries = u.libraries === null ? allLibraries.map((l) => l.id) : [...u.libraries]
    librariesError = ''
    choosingLibraries = u
  }
  async function saveLibraries() {
    const u = choosingLibraries
    if (!u || busy) return
    const next = libraryPayload(editAllLibraries, editChosenLibraries)
    librariesError = await change(u, { libraries: next }, `Libraries updated for ${u.name}`)
    if (!librariesError) choosingLibraries = null
  }
  async function setAdmin(u: AdminUser, on: boolean) {
    // Whoever stops being an admin cannot take it back, so there is no Undo
    // for that, and it is asked first.
    const done = on ? `${u.name} is an admin now` : `${u.name} is not an admin now`
    const error = await change(u, { is_admin: on }, done, !on && u.id === me?.id ? undefined : () => setAdmin(u, !on))
    if (error) snack.show(error)
  }
  let stepping = $state<AdminUser | null>(null)
  async function step() {
    const u = stepping
    if (!u || busy) return
    stepping = null
    await setAdmin(u, false)
  }

  // Remove a person.
  let removing = $state<AdminUser | null>(null)
  async function remove() {
    const u = removing
    if (!u || busy) return
    busy = true
    const myself = u.id === me?.id
    try {
      await api.removeUser(token, u.id)
      // Removing oneself signs this browser out: asking the server again
      // with that token would read as a sign-out from another device.
      if (myself) {
        session.forget(u.id)
        here.go(session.people.length ? '/who' : '/sign-in', { replace: true })
        return
      }
      snack.show(`${u.name} removed`)
    } catch (e) {
      snack.show(say(e))
    } finally {
      busy = false
      removing = null
    }
    load()
  }

  function openMore(u: AdminUser, ev: MouseEvent) {
    const b = ev.currentTarget as HTMLElement
    const r = b.getBoundingClientRect()
    const only = lastAdmin(u, users ?? [])
    const items: MenuItem[] = [
      {
        label: 'Rename',
        run: () => {
          rename = u.name
          renameError = ''
          renaming = u
        },
      },
      {
        label: u.has_password ? 'Set a new password' : 'Give a password',
        run: () => {
          password = ''
          passwordError = ''
          passwording = u
        },
      },
    ]
    if (!u.is_admin) items.push({ label: 'Libraries…', run: () => openLibraries(u) })
    items.push(
      u.is_admin
        ? { label: 'Make a person', run: () => (u.id === me?.id ? (stepping = u) : setAdmin(u, false)), disabled: only }
        : { label: 'Make an admin', run: () => setAdmin(u, true) },
      { label: 'Remove', run: () => (removing = u), disabled: only },
    )
    menu = {
      x: r.right - 240,
      y: r.bottom + 4,
      back: b,
      label: `More for ${u.name}`,
      items,
    }
  }

  // Sign a device out.
  let signingOut = $state<AdminDevice | null>(null)
  async function signOut() {
    const d = signingOut
    if (!d || busy) return
    busy = true
    try {
      await api.signOutToken(token, d.id)
      snack.show(`${d.name} signed out`)
    } catch (e) {
      snack.show(e instanceof ApiError && e.status === 404 ? `${d.name} was signed out already.` : 'It could not be signed out. Try again.')
    } finally {
      busy = false
      signingOut = null
      load()
    }
  }

  // Let a device sign in. The code is typed from the device's own screen,
  // never filled in from the list of what waits (docs/04-api.md, 3.3).
  let pairing = $state(false)
  let pairingN = $state(0)
  function openPairing() {
    pairingN++
    pairing = true
  }

  const peopleColumns = [
    { key: 'name', label: 'Person' },
    { key: 'role', label: 'Role' },
    { key: 'libraries', label: 'Libraries' },
    { key: 'devices', label: 'Devices' },
    { key: 'active', label: 'Last active' },
    { key: 'act', label: '' },
  ] as const
  const deviceColumns = [
    { key: 'device', label: 'Device' },
    { key: 'who', label: 'Signed in as' },
    { key: 'since', label: 'Signed in' },
    { key: 'used', label: 'Last used' },
    { key: 'act', label: '' },
  ] as const
</script>

<div class="head">
  <h1 class="t-headline" tabindex="-1">People and devices</h1>
  <div class="buttons">
    <Button onclick={openPairing}><Icon shape={pairIcon} size={18} />Let a device sign in</Button>
    <Button variant="primary" onclick={openAdd}><Icon shape={plus} size={18} />Add a person</Button>
  </div>
</div>

{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>People and devices could not be read.</Banner></div>
{/if}
{#if pairings.length}
  <div class="banner"><Banner action="Approve" onaction={openPairing}>{waiting(pairings)}</Banner></div>
{/if}

<section aria-labelledby="people-h">
  <h2 class="t-title-m" id="people-h">People</h2>
  {#if users}
    <DataTable label="People" columns={peopleColumns} rows={users}>
      {#snippet cell(u: AdminUser, key: string)}
        {#if key === 'name'}
          <span class="who">
            <Avatar id={u.id} name={u.name} size={32} />
            <span class="two">
              <span>{u.name}</span>
              {#if u.id === me?.id || !u.has_password}<span class="sub">{u.id === me?.id ? 'You' : ''}{u.id === me?.id && !u.has_password ? ' · ' : ''}{u.has_password ? '' : 'Signs in by pairing'}</span>{/if}
            </span>
          </span>
        {:else if key === 'role'}
          {role(u)}
        {:else if key === 'libraries'}
          {#if u.is_admin}
            <span class="two"><span>All</span><span class="sub">Admins see every library</span></span>
          {:else}
            <span class="tnum">{libraryAccess(u, allLibraries.length)}</span>
          {/if}
        {:else if key === 'devices'}
          <span class="tnum">{deviceCount(u.devices)}</span>
        {:else if key === 'active'}
          <span class="tnum">{lastUsed(u.last_active_at)}</span>
        {:else}
          <span class="acts"><IconButton icon={moreIcon} label="More for {u.name}" onclick={(e) => openMore(u, e)} /></span>
        {/if}
      {/snippet}
    </DataTable>
  {/if}
</section>

<section aria-labelledby="devices-h">
  <h2 class="t-title-m" id="devices-h">Signed-in devices</h2>
  {#if signedIn?.length}
    <DataTable label="Signed-in devices" columns={deviceColumns} rows={signedIn}>
      {#snippet cell(d: AdminDevice, key: string)}
        {#if key === 'device'}
          <span class="two"><span>{d.current ? 'This browser' : d.name}</span><span class="sub">{d.current ? d.name : deviceLine(d.client, d.scope, admins.has(d.user.id))}</span></span>
        {:else if key === 'who'}
          {d.user.name}
        {:else if key === 'since'}
          <span class="tnum">{shortDate(d.signed_in_at)}</span>
        {:else if key === 'used'}
          <span class="tnum">{lastUsed(d.last_used_at)}</span>
        {:else if !d.current}
          <span class="acts"><Button variant="text" onclick={() => (signingOut = d)}>Sign out</Button></span>
        {/if}
      {/snippet}
    </DataTable>
  {:else if signedIn}
    <p class="t-body-m none">No device is signed in.</p>
  {/if}
</section>

<Dialog bind:open={adding} title="Add a person">
  <TextField label="Name" bind:value={newName} autocomplete="off" error={addError && !addError.includes('password') && !addError.includes('library') ? addError : ''} />
  <TextField
    label="Password"
    type="password"
    autocomplete="new-password"
    bind:value={newPassword}
    help="At least 10 characters. Without one, they sign in by pairing a device only."
    error={addError.includes('password') ? addError : ''}
  />
  <Switch label="Admin" flush bind:on={newAdmin}>Admins run the server: libraries, people, matches and settings.</Switch>
  {#if newAdmin}
    <p class="t-body-m ink2">Admins see every library.</p>
  {:else}
    <LibraryPicker libraries={allLibraries} bind:all={newAllLibraries} bind:chosen={newChosenLibraries} />
  {/if}
  {#if addError && addError.includes('library')}
    <p class="t-body-m err" role="alert">{addError}</p>
  {/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (adding = false)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={add}>Add person</Button>
  {/snippet}
</Dialog>

<Dialog open={choosingLibraries !== null} title="Libraries for {choosingLibraries?.name ?? ''}" onclose={() => (choosingLibraries = null)}>
  <LibraryPicker libraries={allLibraries} bind:all={editAllLibraries} bind:chosen={editChosenLibraries} />
  {#if librariesError}
    <p class="t-body-m err" role="alert">{librariesError}</p>
  {/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (choosingLibraries = null)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={saveLibraries}>Save</Button>
  {/snippet}
</Dialog>

<Dialog open={renaming !== null} title="Rename {renaming?.name ?? ''}" onclose={() => (renaming = null)}>
  <TextField label="Name" bind:value={rename} autocomplete="off" error={renameError} />
  {#snippet actions()}
    <Button variant="text" onclick={() => (renaming = null)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={saveName}>Rename</Button>
  {/snippet}
</Dialog>

<Dialog open={passwording !== null} title="A new password for {passwording?.name ?? ''}" onclose={() => (passwording = null)}>
  <TextField
    label="New password"
    type="password"
    autocomplete="new-password"
    bind:value={password}
    help="At least 10 characters. Their devices stay signed in."
    error={passwordError}
  />
  {#if passwording?.has_password}
    <p class="t-body-m ink2">Or take their password away: they then sign in by pairing a device only.</p>
  {/if}
  {#snippet actions()}
    {#if passwording?.has_password}<Button variant="text" onclick={() => savePassword(true)}>Take it away</Button>{/if}
    <Button variant="text" onclick={() => (passwording = null)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={() => savePassword()}>Set password</Button>
  {/snippet}
</Dialog>

<Dialog open={removing !== null} title="Remove {removing?.name ?? ''}?" onclose={() => (removing = null)}>
  <p class="t-body-l">
    {removing?.id === me?.id ? 'You' : 'They'} are removed from the server, with {removing?.id === me?.id ? 'your' : 'their'} progress, list and sign-ins. It cannot be undone.
  </p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (removing = null)}>Cancel</Button>
    <Button variant="danger" {busy} onclick={remove}>Remove</Button>
  {/snippet}
</Dialog>

<Dialog open={stepping !== null} title="Make yourself a person?" onclose={() => (stepping = null)}>
  <p class="t-body-l">You can no longer manage the server, and only another admin can make you an admin again.</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (stepping = null)}>Cancel</Button>
    <Button variant="danger" {busy} onclick={step}>Make a person</Button>
  {/snippet}
</Dialog>

<Dialog open={signingOut !== null} title="Sign out {signingOut?.name ?? ''}?" onclose={() => (signingOut = null)}>
  <p class="t-body-l">{signingOut?.user.name ?? ''} will need to sign in on it again.</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (signingOut = null)}>Cancel</Button>
    <Button variant="danger" {busy} onclick={signOut}>Sign out</Button>
  {/snippet}
</Dialog>

<Dialog bind:open={pairing} title="Let a device sign in">
  <p class="t-body-m ink2">Enter the code shown on the device. It is looked up as soon as it is whole, so that you see the device before you approve it.</p>
  {#key pairingN}
    <Pairing oncancel={() => (pairing = false)} ondone={load} />
  {/key}
</Dialog>

{#if menu}
  <Menu {...menu} onclose={() => (menu = null)} />
{/if}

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
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .banner {
    margin-bottom: var(--space-5);
  }
  section {
    margin-bottom: var(--space-8);
  }
  h2 {
    margin: 0 0 var(--space-3);
  }
  .who {
    display: flex;
    align-items: center;
    gap: var(--space-3);
  }
  .two {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .sub,
  .ink2,
  .none {
    color: var(--ink-2);
  }
  .err {
    color: var(--error);
  }
  p {
    margin: 0;
  }
  .acts {
    display: flex;
    justify-content: flex-end;
  }
</style>
