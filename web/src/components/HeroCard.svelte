<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A large card at the top of Home, drawn from Recently added: the wide
     picture with what is new, the title and the overview over it. A home
     video shows its frame and its date, and no overview (A13). -->
<script lang="ts">
  import { img, srcset, type Card } from '../lib/api.ts'
  import { href, label, over } from '../lib/cards.ts'

  let { card, eager = false }: { card: Card; eager?: boolean } = $props()
  const image = $derived(card.images?.backdrop ?? card.images?.thumb)
  const line = $derived(over(card))
  let failed = $state(false)
</script>

<a class="hero" href={href(card)} data-card style:--ph={image?.color ?? card.images?.poster?.color ?? undefined} aria-label={label(card.title, line)}>
  {#if image && !failed}
    <img src={img(image, 1280)} srcset={srcset(image)} sizes="(max-width: 599px) 100vw, 640px" alt="" loading={eager ? 'eager' : 'lazy'} decoding="async" onerror={() => (failed = true)} />
  {/if}
  <span class="text">
    <span class="over t-body-m">{line}</span>
    <span class="t-title-l title">{card.title}</span>
    {#if card.type !== 'video' && card.overview}<span class="ov t-body-m">{card.overview}</span>{/if}
  </span>
</a>

<style>
  .hero {
    position: relative;
    display: block;
    aspect-ratio: 16 / 7;
    border-radius: var(--radius-m);
    background: var(--ph, var(--surface-3));
    color: var(--on-image);
    text-decoration: none;
    overflow: hidden;
  }
  .hero::before {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    background: linear-gradient(180deg, rgba(0, 0, 0, 0.1) 0%, rgba(0, 0, 0, 0.5) 50%, rgba(0, 0, 0, 0.62) 100%);
  }
  .hero:hover::after {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    background: #000;
    opacity: var(--state-hover);
  }
  .hero:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: 2px;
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
  .over,
  .ov {
    color: var(--on-image-2);
  }
  .title {
    overflow-wrap: anywhere;
  }
  .ov {
    max-width: 640px;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  @media (max-width: 599px) {
    .hero {
      aspect-ratio: 16 / 9;
    }
    .ov {
      display: none;
    }
  }
</style>
