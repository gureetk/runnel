<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's last step: what is being scanned, what is left to do,
     what could come next, and the way into Runnel. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import LinkItem from '../../components/LinkItem.svelte'
  import Progress from '../../components/Progress.svelte'
  import { importIcon, library, pair, person, settings } from '../../lib/icons.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { setup } from '../../lib/setup.svelte.ts'
  import { scanLine } from '../../lib/words.ts'

  const token = $derived(session.current?.token ?? '')
  const list = $derived(setup.libraries ?? [])
  const scanning = $derived(list.some((l) => l.scan.state === 'walking' || l.scan.state === 'probing'))

  // While a scan runs, ask every 2 s how far it has got.
  $effect(() => {
    if (!token) return
    let stop = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const tick = async () => {
      // Nothing is asked while the page is hidden.
      if (!document.hidden) await setup.load(token).catch(() => {})
      if (!stop && (scanning || document.hidden)) timer = setTimeout(tick, 2000)
    }
    tick()
    return () => {
      stop = true
      clearTimeout(timer)
    }
  })
</script>

<h1 class="t-headline" tabindex="-1">Runnel is ready</h1>
{#if setup.libraries && !list.length}
  <p class="t-body-l ink2">There is no library yet, so there is nothing to watch.</p>
{/if}
{#each list as l (l.id)}
  <div class="scan">
    <p class="t-body-l ink2">
      {scanLine(l)}
      {#if l.scan.state === 'walking' || l.scan.state === 'probing'}Everything found can be browsed straight away; details and artwork
        follow.{/if}
    </p>
    {#if l.scan.state === 'probing'}<Progress value={l.scan.done ?? 0} max={l.scan.total ?? 0} label="{l.name}: files read" />{/if}
  </div>
{/each}
{#if setup.libraries && (!setup.done('library') || !setup.done('key'))}
  <h2 class="t-title-m">Still to do</h2>
  <div class="todo">
    {#if !setup.done('library')}
      <LinkItem href="/setup/library" icon={library} title="Add a library">A folder of films, shows or home videos</LinkItem>
    {/if}
    {#if !setup.done('key')}
      <LinkItem href="/setup/key" icon={settings} title="Add a metadata key">Until then, titles come from the files' names</LinkItem>
    {/if}
  </div>
{/if}
{#if setup.libraries}
  <h2 class="t-title-m">Next</h2>
  <div class="todo">
    <LinkItem href="/settings/pair" icon={pair} title="Let a device sign in">A TV or a phone, by the code it shows</LinkItem>
    <LinkItem href="/server/import" icon={importIcon} title="Import from Jellyfin">Its matches, and each person's played marks</LinkItem>
    <LinkItem href="/server/people" icon={person} title="Add a person">Each with their own marks and lists</LinkItem>
  </div>
{/if}
<div><Button variant="primary" onclick={() => here.go('/')}>Open Runnel</Button></div>

<style>
  .scan {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .todo {
    border-radius: var(--radius-m);
    background: var(--surface-1);
    padding: var(--space-1);
  }
</style>
