<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The anime profile's two files: each file's name, project source, licence
     and refresh interval, shared by About and the anime notice in
     LibraryKind (D54; docs/04-api.md, section 8.1). -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import type { AnimeFile } from '../lib/api.ts'
  import { animeLine, every, sourcePlace } from '../lib/serveradmin.ts'
  import { external } from '../lib/icons.ts'

  let { files, showStatus = false, compact = false }: { files: AnimeFile[]; showStatus?: boolean; compact?: boolean } = $props()
</script>

{#each files as f (f.name)}
  <div class="file" class:compact>
    <span class="t-body-l">{f.name}</span>
    <span class="t-body-m ink2">
      From <a class="link" href={f.source} target="_blank" rel="noopener noreferrer">{sourcePlace(f.source)}<Icon shape={external} size={16} /></a>.
      {f.licence ? `${f.licence}.` : 'It names no licence.'}
      {every(f.every_days)}.
    </span>
    {#if showStatus}<span class="t-body-m ink2">{animeLine(f)}</span>{/if}
    {#if f.error}<span class="t-body-m error">{f.error}</span>{/if}
  </div>
{/each}

<style>
  .file {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: var(--space-2) var(--space-4);
    overflow-wrap: anywhere;
  }
  .file.compact {
    padding: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .error {
    color: var(--error);
    overflow-wrap: anywhere;
  }
  .link {
    display: inline;
    color: var(--primary);
    font-weight: 500;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .link :global(svg) {
    display: inline-block;
    vertical-align: -3px;
    margin-left: 2px;
  }
  .link:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
    border-radius: var(--radius-xs, 4px);
  }
</style>
