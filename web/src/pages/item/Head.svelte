<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The top of an item's page: the title, the meta line with the rating,
     the info chips, the actions with the main one first, the line under
     them, and the overview; beside them, the item's short facts
     (docs/18-web-interface.md, section 5, A film). -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from '../../components/Icon.svelte'
  import InfoChips from '../../components/InfoChips.svelte'
  import { star } from '../../lib/icons.ts'
  import { rating, type Fact } from '../../lib/item.ts'

  let {
    title,
    eyebrow,
    meta,
    stars,
    chips,
    onchips,
    actions,
    note,
    warn = false,
    overview,
    facts = [],
  }: {
    title: string
    eyebrow?: Snippet
    meta: string[]
    stars?: number
    chips?: string[] | null | false
    onchips?: () => void
    actions: Snippet
    note?: string
    warn?: boolean
    overview?: string
    facts?: Fact[]
  } = $props()
</script>

<div class="head">
  <div class="main">
    {#if eyebrow}{@render eyebrow()}{/if}
    <h1 class="t-display" tabindex="-1">{title}</h1>
    {#if meta.length || stars}
      <p class="meta t-body-l">
        {#each meta as m (m)}<span>{m}</span>{/each}
        {#if stars}<span class="stars" aria-label="Rated {rating(stars)} out of 10"><Icon shape={star} size={18} />{rating(stars)}</span>{/if}
      </p>
    {/if}
    {#if chips !== false && onchips}<InfoChips chips={chips ?? null} onopen={onchips} />{/if}
    <div class="acts">{@render actions()}</div>
    {#if note}<p class="note t-body-m" class:warn>{note}</p>{/if}
    {#if overview}<p class="ov t-body-l">{overview}</p>{/if}
  </div>
  {#if facts.length}
    <dl class="facts t-body-m">
      {#each facts as [k, v] (k)}<div><dt>{k}</dt><dd>{v}</dd></div>{/each}
    </dl>
  {/if}
</div>

<style>
  .head {
    display: flex;
    gap: 56px;
    align-items: flex-start;
    flex: 1;
    min-width: 0;
    max-width: 100%;
  }
  .main {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    width: 760px;
    max-width: 100%;
    min-width: 0;
  }
  h1 {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
    align-items: center;
    margin: 0;
    font-variant-numeric: tabular-nums;
  }
  .stars {
    display: inline-flex;
    gap: 4px;
    align-items: center;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
    margin-top: 4px;
  }
  .note {
    margin: -8px 0 0;
    color: var(--ink-2);
  }
  .note.warn {
    color: var(--warn);
  }
  .ov {
    margin: 4px 0 0;
    max-width: 70ch;
  }
  .facts {
    flex: 1;
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 6px 16px;
    margin: 0;
    padding-top: 64px;
    min-width: 0;
  }
  .facts div {
    display: contents;
  }
  dt {
    color: var(--ink-2);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  @media (max-width: 1099px) {
    .head {
      flex-direction: column;
      gap: var(--space-6);
    }
    .facts {
      padding-top: 0;
    }
  }
</style>
