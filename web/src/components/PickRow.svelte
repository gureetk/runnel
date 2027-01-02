<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The random picks at the top of Home (docs/18-web-interface.md, section 5,
     Home; D127): up to three large cards, and one button that shows another
     three. The button sits over the row, outside every card's link. -->
<script lang="ts">
  import IconButton from './IconButton.svelte'
  import PickCard from './PickCard.svelte'
  import type { Card } from '../lib/api.ts'
  import { arrows } from '../lib/arrows.ts'
  import { shuffle } from '../lib/icons.ts'
  import { atOnce } from '../lib/pick.ts'

  let {
    cards,
    count,
    shuffling = false,
    announcement = '',
    onshuffle,
  }: {
    cards: Card[]
    count: number
    shuffling?: boolean
    announcement?: string
    onshuffle: () => void
  } = $props()

  // Under 600 px the next card shows at the edge, which is enough for the
  // browser to leave it there when Tab moves to it: bring it in whole. Not for
  // a press, which would then end on another card than it began on.
  function bringIn(e: FocusEvent) {
    const card = e.target as HTMLElement
    if (card.matches(':focus-visible')) card.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }
</script>

<section class="picks" aria-label="Random picks">
  <ul class="cards" use:arrows onfocusin={bringIn}>
    <!-- By place and not by id: the cards are replaced together, and the focus
         stays on the one it was on. -->
    {#each cards as card}<li><PickCard {card} /></li>{/each}
  </ul>
  {#if count > atOnce}
    <div class="shuffle">
      <IconButton icon={shuffle} label="Show another three" variant="image" busy={shuffling} onclick={onshuffle} />
    </div>
  {/if}
  <p class="visually-hidden" aria-live="polite" aria-atomic="true">{announcement}</p>
</section>

<style>
  .picks {
    position: relative;
    min-width: 0;
  }
  .cards {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    /* Three columns with one or two cards too, so that a card does not grow. */
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 20px;
  }
  .shuffle {
    position: absolute;
    top: 12px;
    right: 12px;
    z-index: 3;
  }
  @media (max-width: 899px) {
    .cards {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 599px) {
    .cards {
      display: flex;
      gap: var(--space-3);
      /* Room for the focus ring, which the scrolling box would cut. */
      padding: 6px;
      margin: -6px;
      overflow-x: auto;
      scroll-snap-type: x mandatory;
      scroll-padding-inline: 6px;
      scrollbar-width: none;
    }
    .cards::-webkit-scrollbar {
      display: none;
    }
    .cards li {
      flex: none;
      width: 88%;
      scroll-snap-align: start;
    }
    /* On the first card, which leaves 12% of the row to the next one. */
    .shuffle {
      --ibtn-web: 44px;
      right: calc(12% + 12px);
    }
  }
</style>
