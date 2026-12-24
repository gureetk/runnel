<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- An item as a card: a poster (2:3) in grids and Recently added, or a wide
     card (16:9) in Continue watching and Next up. A link to the item's page,
     or in those two rows to the player, named for screen readers by its
     title and its second line. Its menu (components/CardMenu.svelte) finds
     it by its id. -->
<script lang="ts">
  import Art from './Art.svelte'
  import ArtMarks from './ArtMarks.svelte'
  import type { Card } from '../lib/api.ts'
  import { cardTitle, href, label, left, played, progress, sub, type Context } from '../lib/cards.ts'
  import { note, playAddress } from '../lib/player/go.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { register } from '../lib/marks.svelte.ts'

  let {
    card,
    shape = 'poster',
    ctx = 'grid',
    line,
    sizes,
    eager = false,
  }: { card: Card; shape?: 'poster' | 'wide'; ctx?: Context; line?: string; sizes?: string; eager?: boolean } = $props()

  const title = $derived(cardTitle(card))
  const second = $derived(line ?? sub(card, ctx))
  const away = $derived(libraries.away(card))
  // A wide card shows an episode's or a video's frame, or else a film's
  // backdrop; a poster card shows the poster, or a video's frame whole.
  const image = $derived(
    shape === 'wide' ? (card.images?.thumb ?? card.images?.backdrop ?? card.images?.poster) : (card.images?.poster ?? card.images?.thumb),
  )
  const contain = $derived(shape === 'poster' && !card.images?.poster && !!card.images?.thumb)
  const p = $derived(progress(card))
  const done = $derived(played(card))
  // In Continue watching and Next up a card plays at once.
  const playing = $derived((ctx === 'continue' || ctx === 'next') && !!card.play && card.available && !away)

  // A mark made anywhere shows on this card at once.
  $effect(() => register(card))
</script>

<a
  class="card {shape}"
  href={playing ? playAddress(card.id) : href(card)}
  data-card
  data-id={card.id}
  aria-label={label(playing ? `${left(card) ? 'Resume' : 'Play'} ${title}` : title, second, [done && 'played', away && 'its file is away'])}
  onclick={playing ? note : undefined}
>
  <Art {image} ratio={shape === 'wide' ? '16 / 9' : '2 / 3'} sizes={sizes ?? (shape === 'wide' ? '300px' : '160px')} {title} {away} {contain} {eager}>
    <ArtMarks played={done} fresh={ctx === 'recent' ? (card.new_episodes ?? 0) : 0} {away} progress={p} />
  </Art>
  <span class="text">
    <span class="title {shape === 'wide' ? 't-title-s' : 't-body-m'}">{title}</span>
    {#if second}<span class="sub t-body-m">{second}</span>{/if}
  </span>
</a>

<style>
  .card {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 0;
    color: var(--ink);
    text-decoration: none;
    border-radius: var(--radius-s);
  }
  .card:focus-visible {
    outline: none;
  }
  .card:focus-visible :global(.art) {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: 2px;
  }
  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .title {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  .wide .title {
    -webkit-line-clamp: 1;
    line-clamp: 1;
  }
  .sub {
    color: var(--ink-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
