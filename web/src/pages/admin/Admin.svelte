<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The administration pages' frame, for admins: a second list beside the
     rail, with the server's name, its version and how long it has been up,
     then the pages; under 900 px a menu chip at the top instead. This file
     and the pages it imports are loaded when an address under /server is
     first opened, not with the first load (docs/02-architecture.md, section
     9.1). -->
<script lang="ts">
  import { tick } from 'svelte'
  import Icon from '../../components/Icon.svelte'
  import MenuChip from '../../components/MenuChip.svelte'
  import NotFound from '../NotFound.svelte'
  import Overview from './Overview.svelte'
  import Libraries from './Libraries.svelte'
  import Names from './Names.svelte'
  import People from './People.svelte'
  import { api, type Stats } from '../../lib/api.ts'
  import { adminPages, uptime } from '../../lib/admin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { server } from '../../lib/server.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { library as libraryIcon, person as personIcon, stats as statsIcon } from '../../lib/icons.ts'

  let { section, rest }: { section: string; rest: string[] } = $props()

  const icons = { '': statsIcon, libraries: libraryIcon, people: personIcon } as const
  // A page of the list, or under one: How names were read is
  // /server/libraries/{id}/names, under Libraries.
  const names = $derived(section === 'libraries' && rest.length === 2 && /^[1-9][0-9]*$/.test(rest[0]) && rest[1] === 'names' ? Number(rest[0]) : 0)
  const page = $derived(adminPages.find((p) => p.key === section && (!rest.length || names)))

  // The server's numbers, for the list's line and for Overview, every 5 s
  // while a page of it is open.
  let stats = $state<Stats | null>(null)
  $effect(() => {
    const token = session.current?.token
    if (!token) return
    const load = () => {
      if (!document.hidden) api.stats(token).then((s) => (stats = s)).catch(() => {})
    }
    load()
    const timer = setInterval(load, 5000)
    return () => clearInterval(timer)
  })

  // The frame arrives after App has moved the focus for a new address, so
  // it puts the focus on its heading itself, when the tab came from another
  // address.
  $effect(() => {
    void section
    void names
    if (here.moved) tick().then(() => document.querySelector<HTMLElement>('main h1[tabindex="-1"]')?.focus())
  })

  const href = (key: string) => (key ? `/server/${key}` : '/server')
</script>

<div class="admin">
  <nav class="side" aria-label="Server">
    <div class="who">
      <span class="t-title-l name">{server.info?.name ?? ''}</span>
      <span class="t-body-m ink2 tnum">Runnel {stats?.version ?? server.info?.version ?? ''}{stats ? ` · ${uptime(stats.started_at)}` : ''}</span>
    </div>
    <ul>
      {#each adminPages as p (p.key)}
        <li>
          <a class="li" href={href(p.key)} aria-current={page?.key === p.key ? 'page' : undefined}>
            <Icon shape={icons[p.key]} />
            <span class="t-body-l">{p.name}</span>
          </a>
        </li>
      {/each}
    </ul>
  </nav>
  <div class="content">
    <div class="chip">
      <MenuChip
        label="Server page"
        options={adminPages.map((p) => ({ value: p.key as string, label: p.name as string }))}
        value={page?.key ?? ''}
        text={page?.name ?? 'Server'}
        onchange={(v) => here.go(href(v))}
      />
    </div>
    {#if !page}
      <NotFound />
    {:else}
      {#if names}
        {#key names}<Names id={names} />{/key}
      {:else if page.key === 'libraries'}
        <Libraries />
      {:else if page.key === 'people'}
        <People />
      {:else}
        <Overview {stats} />
      {/if}
    {/if}
  </div>
</div>

<style>
  .admin {
    display: grid;
    grid-template-columns: 256px minmax(0, 1fr);
    margin: calc(-1 * var(--space-6)) 0 0 calc(-1 * var(--space-6));
    min-height: 100vh;
  }
  @media (min-width: 1240px) {
    .admin {
      margin-left: calc(-1 * var(--space-8));
    }
  }
  .side {
    position: sticky;
    top: 0;
    align-self: start;
    height: 100vh;
    overflow-y: auto;
    padding: 28px 12px;
    background: var(--surface-1);
  }
  .who {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 4px 12px 20px;
    overflow-wrap: anywhere;
  }
  .ink2 {
    color: var(--ink-2);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .li {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 48px;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-s);
    color: var(--ink);
    text-decoration: none;
  }
  .li :global(svg) {
    color: var(--ink-2);
  }
  .li:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .li:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .li[aria-current='page'] {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  .li[aria-current='page'] :global(svg) {
    color: var(--on-primary-c);
  }
  .content {
    min-width: 0;
    max-width: 1024px;
    padding: 32px 0 0 32px;
  }
  .chip {
    display: none;
  }
  @media (max-width: 899px) {
    .admin {
      display: block;
      margin: 0;
    }
    .side {
      display: none;
    }
    .content {
      padding: 0;
    }
    .chip {
      display: block;
      margin-bottom: var(--space-4);
    }
  }
</style>
