<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- An item's picture in a box of its shape, in its placeholder colour until
     it loads, lazily. Without a picture, a plain tile with the title. An item
     that is away is dimmed. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import { img, srcset, type Image } from '../lib/api.ts'

  let {
    image,
    ratio,
    sizes,
    title,
    away = false,
    contain = false,
    eager = false,
    children,
  }: {
    image: Image | undefined
    ratio: string
    sizes: string
    title: string
    away?: boolean
    contain?: boolean
    eager?: boolean
    children?: Snippet
  } = $props()

  let failed = $state(false)
</script>

<span class="art" class:away style:aspect-ratio={ratio} style:--ph={image?.color ?? undefined}>
  {#if image && !failed}
    <img
      src={img(image, 342)}
      srcset={srcset(image)}
      {sizes}
      alt=""
      loading={eager ? 'eager' : 'lazy'}
      decoding="async"
      class:contain
      onerror={() => (failed = true)}
    />
  {:else}
    <span class="noart t-body-m" aria-hidden="true">{title}</span>
  {/if}
  {#if children}{@render children()}{/if}
</span>

<style>
  .art {
    position: relative;
    display: block;
    width: 100%;
    border-radius: var(--radius-s);
    background: var(--ph, var(--surface-3));
    overflow: hidden;
  }
  .art::before {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    background: #000;
    opacity: 0;
    pointer-events: none;
    transition: opacity var(--dur-short);
  }
  :global([data-card]:hover) .art::before,
  :global([data-card]:active) .art::before {
    opacity: var(--state-pressed);
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  img.contain {
    object-fit: contain;
  }
  .away img {
    opacity: var(--unavailable-art);
  }
  .noart {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-3);
    background: var(--surface-3);
    color: var(--ink-2);
    text-align: center;
    overflow-wrap: anywhere;
    overflow: hidden;
  }
</style>
