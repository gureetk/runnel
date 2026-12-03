<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- About: the version, the server, the licence and the source code, the
     licences of what Runnel ships, and the notice TMDB asks of a client
     (docs/06-library-and-metadata.md, section 6.4). -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Icon from '../../components/Icon.svelte'
  import { external } from '../../lib/icons.ts'
  import { server } from '../../lib/server.svelte.ts'
  import { theme } from '../../lib/theme.svelte.ts'
  import lockupLagoon from '../../brand/runnel-lockup-lagoon.svg'
  import lockupPaper from '../../brand/runnel-lockup-paper.svg'

  const source = 'https://github.com/gureetk/runnel'
</script>

<img class="lockup" src={theme.current === 'paper' ? lockupPaper : lockupLagoon} alt="Runnel" height="40" />

<Block title="This server">
  <SettingRow label="Runnel">
    {#snippet trail()}<span class="tnum">{server.info?.version ?? ''}</span>{/snippet}
  </SettingRow>
  <SettingRow label="Server's name">
    {#snippet trail()}{server.info?.name ?? ''}{/snippet}
  </SettingRow>
</Block>

<Block title="Licence">
  <SettingRow label="Licence and source code" line="Runnel is free software under the GNU General Public License, version 3 or later.">
    {#snippet trail()}<a class="link" href={source} target="_blank" rel="noopener noreferrer">Source code<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
  <SettingRow label="Open-source licences" line="Svelte, the Figtree typeface, SQLite and its Go driver, and Go's own libraries.">
    {#snippet trail()}<a class="link" href="/licences.txt" target="_blank" rel="noopener">Read them<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
</Block>

<Block title="Details from TMDB">
  <SettingRow label="This product uses the TMDB API but is not endorsed or certified by TMDB.">
    {#snippet trail()}<a class="link" href="https://www.themoviedb.org/" target="_blank" rel="noopener noreferrer">TMDB<Icon shape={external} size={18} /></a>{/snippet}
  </SettingRow>
</Block>

<style>
  .lockup {
    display: block;
    margin-bottom: var(--space-6);
  }
  .link {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    color: var(--primary);
    font-weight: 500;
    white-space: nowrap;
  }
  .link:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
    border-radius: var(--radius-xs, 4px);
  }
</style>
