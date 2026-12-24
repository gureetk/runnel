<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- An episode in a series' list: its frame with the played mark or its
     progress, "5. The Quiet Morning" (or its title alone without a number,
     A5), its length, date and what is left, two lines of its overview, and
     at its end the played toggle and More. An episode has no page of its
     own (D30): pressing it plays it. -->
<script lang="ts">
  import Art from './Art.svelte'
  import ArtMarks from './ArtMarks.svelte'
  import IconButton from './IconButton.svelte'
  import type { Card } from '../lib/api.ts'
  import { check, more } from '../lib/icons.ts'
  import { episodeLine, episodeTitle } from '../lib/item.ts'
  import { played, progress } from '../lib/cards.ts'
  import { register } from '../lib/marks.svelte.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { note, playAddress } from '../lib/player/go.ts'

  let {
    episode,
    busy = false,
    ontoggle,
    onmore,
  }: { episode: Card; busy?: boolean; ontoggle: () => void; onmore: (e: MouseEvent) => void } = $props()

  const title = $derived(episodeTitle(episode))
  const done = $derived(played(episode))
  const away = $derived(libraries.away(episode))
  const playable = $derived(episode.available && !away)
  $effect(() => register(episode))
</script>

<li class="ep" data-episode={episode.id}>
  <span class="thumb">
    <Art image={episode.images?.thumb} ratio="16 / 9" sizes="240px" {title} {away}>
      <ArtMarks played={done} {away} progress={progress(episode)} />
    </Art>
  </span>
  <span class="text">
    <h3 class="t-title-s">
      {#if playable}<a href={playAddress(episode.id)} aria-label="Play {title}" onclick={note}>{title}</a>{:else}{title}{/if}
    </h3>
    <span class="line t-body-m">{[episodeLine(episode), away ? 'Its file is away' : null].filter(Boolean).join(' · ')}</span>
    {#if episode.overview}<span class="ov t-body-m">{episode.overview}</span>{/if}
  </span>
  <span class="acts">
    <IconButton icon={check} label={done ? 'Played' : 'Mark as played'} pressed={done} {busy} onclick={ontoggle} />
    <IconButton icon={more} label="More for {title}" onclick={onmore} />
  </span>
</li>

<style>
  .ep {
    position: relative;
    display: flex;
    gap: var(--space-4);
    padding: 8px;
    border-radius: var(--radius-s);
  }
  .ep:hover {
    background: var(--surface-2);
  }
  .thumb {
    width: 240px;
    flex: none;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    max-width: 820px;
  }
  h3 {
    margin: 0;
    overflow-wrap: anywhere;
  }
  /* The whole line plays: the link is stretched over it, under the buttons. */
  h3 a {
    color: inherit;
    text-decoration: none;
  }
  h3 a::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: var(--radius-s);
  }
  h3 a:focus-visible {
    outline: none;
  }
  h3 a:focus-visible::after {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -2px;
  }
  .line,
  .ov {
    color: var(--ink-2);
  }
  .line {
    font-variant-numeric: tabular-nums;
  }
  .ov {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .acts {
    position: relative;
    display: flex;
    gap: 4px;
    margin-left: auto;
    align-self: center;
    flex: none;
  }
  @media (max-width: 599px) {
    .ep {
      flex-wrap: wrap;
      gap: var(--space-3);
    }
    .thumb {
      width: 128px;
    }
    .text {
      flex: 1;
    }
    .ov {
      display: none;
    }
    .acts {
      align-self: flex-start;
    }
  }
</style>
