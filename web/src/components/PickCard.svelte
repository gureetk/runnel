<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One of the large cards at the top of Home (docs/18-web-interface.md,
     section 5, Home; D127): the wide picture with what it is, the title and,
     from 1280 px, the overview over it. The whole card opens the item's page.
     It is 16:9 at every width, so that a 16:9 picture is not trimmed. -->
<script lang="ts">
  import { img, srcset, type Card } from '../lib/api.ts'
  import { href, label } from '../lib/cards.ts'
  import { register } from '../lib/marks.svelte.ts'
  import { pickLine } from '../lib/pick.ts'

  let { card }: { card: Card } = $props()
  const image = $derived(card.images?.backdrop)
  const line = $derived(pickLine(card))
  // The picture that could not be loaded: the card's next one is tried anew.
  let failed = $state('')

  // The item's page draws from a card on screen before its detail arrives.
  $effect(() => register(card))
</script>

<a class="pick" href={href(card)} data-card style:--ph={image?.color ?? card.images?.poster?.color ?? undefined} aria-label={label(card.title, line)}>
  {#if image && failed !== image.key}
    <!-- A new picture is a new element: until it loads, the card shows its
         colour and not the picture of the title before it. -->
    {#key image.key}
      <img
        src={img(image, 1280)}
        srcset={srcset(image)}
        sizes="(max-width: 599px) 88vw, (max-width: 899px) 50vw, 33vw"
        alt=""
        loading="eager"
        decoding="async"
        onerror={() => (failed = image.key)}
      />
    {/key}
  {/if}
  <span class="text">
    <span class="line t-body-m">{line}</span>
    <span class="title t-title-l">{card.title}</span>
    {#if card.overview}<span class="ov t-body-m">{card.overview}</span>{/if}
  </span>
</a>

<style>
  .pick {
    position: relative;
    display: block;
    aspect-ratio: 16 / 9;
    border-radius: var(--radius-m);
    background: var(--ph, var(--surface-3));
    color: var(--on-image);
    text-decoration: none;
    overflow: hidden;
  }
  /* The shade is measured from the foot, where the text is: each stop goes
     with a line of it, so that it can be read on white artwork. */
  .pick::before {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    background: linear-gradient(
      180deg,
      rgba(0, 0, 0, 0.1) 0,
      rgba(0, 0, 0, 0.14) calc(100% - 190px),
      rgba(0, 0, 0, 0.42) calc(100% - 150px),
      rgba(0, 0, 0, 0.66) calc(100% - 114px),
      rgba(0, 0, 0, 0.86) 100%
    );
  }
  .pick:hover::after {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    background: #000;
    opacity: var(--state-hover);
  }
  img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .text {
    position: absolute;
    z-index: 2;
    left: 20px;
    right: 20px;
    bottom: 18px;
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .line,
  .ov {
    color: var(--on-image-2);
  }
  .line,
  .title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ov {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  @media (max-width: 1279px) {
    .pick::before {
      background: linear-gradient(
        180deg,
        rgba(0, 0, 0, 0.1) 0,
        rgba(0, 0, 0, 0.14) calc(100% - 144px),
        rgba(0, 0, 0, 0.42) calc(100% - 104px),
        rgba(0, 0, 0, 0.66) calc(100% - 68px),
        rgba(0, 0, 0, 0.86) 100%
      );
    }
    .ov {
      display: none;
    }
  }
</style>
