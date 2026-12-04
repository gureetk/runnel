<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The backdrop across the top of an item's page, faded into the page
     downwards and to the left, with Back on it. Dimmed while the item's
     file is away. -->
<script lang="ts">
  import IconButton from './IconButton.svelte'
  import { img, srcset, type Image } from '../lib/api.ts'
  import { back } from '../lib/icons.ts'
  import { here } from '../lib/location.svelte.ts'

  let { image, height = 540, away = false }: { image?: Image; height?: number; away?: boolean } = $props()
  let failed = $state(false)
</script>

<div class="back" style:--h="{height}px" style:--ph={image?.color ?? undefined} class:none={!image}>
  {#if image && !failed}
    <img class:away src={img(image, 1280)} srcset={srcset(image)} sizes="100vw" alt="" decoding="async" onerror={() => (failed = true)} />
  {/if}
  <span class="fade"></span>
  <span class="btn"><IconButton icon={back} label="Back" variant={image ? 'image' : 'standard'} onclick={() => here.back()} /></span>
</div>

<style>
  .back {
    position: absolute;
    inset: 0 0 auto 0;
    height: var(--h);
    background: var(--ph, transparent);
    overflow: hidden;
  }
  .none {
    height: 72px;
    background: none;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  img.away {
    opacity: var(--unavailable-art);
  }
  .fade {
    position: absolute;
    inset: 0;
    background:
      linear-gradient(180deg, color-mix(in srgb, var(--bg) 15%, transparent) 0%, color-mix(in srgb, var(--bg) 35%, transparent) 45%, var(--bg) 100%),
      linear-gradient(90deg, var(--bg) 0%, transparent 55%);
  }
  .none .fade {
    display: none;
  }
  /* Above the page's content, which starts over the backdrop: a click on
     Back is Back's. */
  .btn {
    position: absolute;
    z-index: 1;
    left: 16px;
    top: 20px;
  }
  @media (max-width: 599px) {
    .back {
      height: min(var(--h), 56vw);
    }
    .btn {
      left: 8px;
      top: 8px;
    }
  }
</style>
