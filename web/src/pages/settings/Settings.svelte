<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Settings: a list of its pages on the left and the chosen one on the
     right. Under 600 px the list is a page of its own, at /settings, and
     each page has a way back to it. -->
<script lang="ts">
  import Icon from '../../components/Icon.svelte'
  import Account from './Account.svelte'
  import Languages from './Languages.svelte'
  import Appearance from './Appearance.svelte'
  import SubtitleAppearance from './SubtitleAppearance.svelte'
  import Playback from './Playback.svelte'
  import About from './About.svelte'
  import Pair from './Pair.svelte'
  import { audio, chevL, info, pair, person, play, subtitles, theme as themeIcon } from '../../lib/icons.ts'
  import { settingsNames as names, type SettingsPage } from '../../lib/settings.ts'

  let { section }: { section: SettingsPage | '' } = $props()

  const pages = [
    { key: 'account', icon: person },
    { key: 'languages', icon: audio },
    { key: 'subtitles', icon: subtitles },
    { key: 'playback', icon: play },
    { key: 'appearance', icon: themeIcon },
    { key: 'pair', icon: pair },
    { key: 'about', icon: info },
  ] as const
  // From 600 px, /settings shows Account.
  const shown = $derived<SettingsPage>(section || 'account')
</script>

<div class="settings" class:list={!section}>
  <div class="head">
    <a class="up" href="/settings" aria-label="All settings" title="All settings"><Icon shape={chevL} /></a>
    <h1 class="t-headline" tabindex="-1">Settings</h1>
  </div>
  <div class="cols">
    <nav aria-label="Settings">
      <ul>
        {#each pages as p (p.key)}
          <li>
            <a class="li" href="/settings/{p.key}" aria-current={shown === p.key ? 'page' : undefined}>
              <Icon shape={p.icon} />
              <span class="t-body-l">{names[p.key]}</span>
            </a>
          </li>
        {/each}
      </ul>
    </nav>
    <div class="page">
      <h2 class="t-title-l name">{names[shown]}</h2>
      {#key shown}
        {#if shown === 'account'}<Account />
        {:else if shown === 'languages'}<Languages />
        {:else if shown === 'subtitles'}<SubtitleAppearance />
        {:else if shown === 'playback'}<Playback />
        {:else if shown === 'appearance'}<Appearance />
        {:else if shown === 'pair'}<Pair />
        {:else}<About />{/if}
      {/key}
    </div>
  </div>
</div>

<style>
  .settings {
    display: flex;
    flex-direction: column;
    gap: var(--space-6);
  }
  .head {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  h1 {
    margin: 0;
    outline: none;
  }
  .up {
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 40px;
    margin-left: -8px;
    border-radius: var(--radius-full);
    color: var(--ink);
  }
  .up:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .up:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .cols {
    display: flex;
    gap: var(--space-10);
    align-items: flex-start;
  }
  nav {
    flex: none;
    width: 260px;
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
    position: relative;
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
  .page {
    flex: 1;
    min-width: 0;
    max-width: 720px;
  }
  .up,
  .name {
    display: none;
  }
  @media (max-width: 599px) {
    .cols {
      display: block;
    }
    nav {
      width: auto;
    }
    .list .page,
    .settings:not(.list) nav {
      display: none;
    }
    .settings:not(.list) .up {
      display: inline-flex;
    }
    .name {
      display: block;
      margin: 0 0 var(--space-4);
    }
  }
</style>
