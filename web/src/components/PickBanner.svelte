<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The random pick banner at the top of Home (docs/18-web-interface.md,
     section 5, Home; D103): one full-width backdrop banner with Play/Resume,
     My list with Undo, and Shuffle. The picture and the title open the item's
     page; the buttons sit outside that link. -->
<script lang="ts">
  import Button from './Button.svelte'
  import Icon from './Icon.svelte'
  import IconButton from './IconButton.svelte'
  import { img, srcset, type PickEntry } from '../lib/api.ts'
  import { href } from '../lib/cards.ts'
  import { listAdd, listOn, play as playIcon, shuffle as shuffleIcon } from '../lib/icons.ts'
  import { register, setListed } from '../lib/marks.svelte.ts'
  import { pickEyebrow, pickMeta, pickPlayLabel } from '../lib/pick.ts'
  import { play } from '../lib/player/go.ts'
  import { snack } from '../lib/snack.svelte.ts'

  let {
    pick,
    skip,
    count,
    shuffling = false,
    announcement = '',
    onshuffle,
  }: {
    pick: PickEntry
    skip: number
    count: number
    shuffling?: boolean
    announcement?: string
    onshuffle: () => void
  } = $props()

  const card = $derived(pick.item)
  const image = $derived(card.images?.backdrop)
  const eyebrow = $derived(pickEyebrow(card, skip, count))
  const meta = $derived(pickMeta(card))
  const playWord = $derived(pickPlayLabel(pick.play_position_ms))
  const listed = $derived(!!card.listed_at)

  let failed = $state(false)
  let listBusy = $state(false)
  let textHeight = $state(0)

  $effect(() => {
    void image?.key
    failed = false
  })

  // Keep My list state in sync with changes made anywhere on the page.
  $effect(() => register(card))

  async function toggleList() {
    if (listBusy) return
    listBusy = true
    try {
      await setListed(card.id, !listed)
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      listBusy = false
    }
  }
</script>

<section
  class="banner"
  aria-labelledby="pick-title"
  style:--ph={image?.color ?? card.images?.poster?.color ?? undefined}
  style:--th="{textHeight}px"
>
  <div class="media" aria-hidden="true">
    {#if image && !failed}
      <img
        src={img(image, 1280)}
        srcset={srcset(image)}
        sizes="(max-width: 599px) 205vw, calc(100vw - 160px)"
        alt=""
        loading="eager"
        decoding="async"
        onerror={() => (failed = true)}
      />
    {/if}
  </div>

  {#if count > 1}
    <div class="shuffle">
      <IconButton
        icon={shuffleIcon}
        label="Show another pick"
        variant="image"
        busy={shuffling}
        onclick={onshuffle}
      />
    </div>
  {/if}

  <div class="content" bind:offsetHeight={textHeight}>
    <p class="eyebrow t-body-m">{eyebrow}</p>
    <h2 class="title" id="pick-title">
      <a class="open" href={href(card)}>{card.title}</a>
    </h2>
    {#if meta}<p class="meta t-body-m tnum">{meta}</p>{/if}
    {#if card.overview}<p class="ov">{card.overview}</p>{/if}
    <div class="acts">
      <Button variant="primary" onclick={() => play(pick.play_item)}>
        <Icon shape={playIcon} size={20} />{playWord}
      </Button>
      <button
        class="list-btn"
        type="button"
        aria-pressed={listed}
        aria-busy={listBusy || undefined}
        onclick={toggleList}
      >
        <Icon shape={listed ? listOn : listAdd} size={20} />
        <span>My list</span>
      </button>
    </div>
  </div>

  <p class="visually-hidden" aria-live="polite" aria-atomic="true">{announcement}</p>
</section>

<style>
  .banner {
    position: relative;
    isolation: isolate;
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    height: 440px;
    padding: 0;
    border-radius: var(--radius-m);
    color: var(--on-image);
  }
  .media {
    position: absolute;
    inset: 0;
    z-index: -1;
    border-radius: inherit;
    overflow: hidden;
    background: var(--ph, var(--surface-3));
  }
  /* Fade the darkening across the banner itself, following the measured height
     of the text block so contrast holds on bright artwork without a hard edge. */
  .media::after {
    content: '';
    position: absolute;
    inset: 0;
    background: linear-gradient(
      180deg,
      rgba(0, 0, 0, 0.1) 0,
      rgba(0, 0, 0, 0.14) calc(100% - var(--th, 240px) - 150px),
      rgba(0, 0, 0, 0.4) calc(100% - var(--th, 240px) - 70px),
      rgba(0, 0, 0, 0.66) calc(100% - var(--th, 240px) + 8px),
      rgba(0, 0, 0, 0.86) 100%
    );
  }
  .media img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .shuffle {
    position: absolute;
    top: 20px;
    right: 20px;
    z-index: 2;
  }
  .content {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
    padding: 0 32px 28px;
  }
  .eyebrow,
  .meta,
  .ov {
    color: var(--on-image-2);
  }
  .title {
    margin: 0;
    font-size: 40px;
    line-height: 48px;
    font-weight: 400;
    color: var(--on-image);
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  /* The picture and title open the item's page; the buttons sit above it. */
  .open {
    color: inherit;
    text-decoration: none;
  }
  .open::after {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 1;
    border-radius: var(--radius-m);
  }
  .open:focus-visible {
    outline: none;
  }
  .open:focus-visible::after {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .ov {
    font-size: 16px;
    line-height: 24px;
    font-weight: 400;
    max-width: 560px;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .acts {
    position: relative;
    z-index: 2;
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 8px;
  }
  .list-btn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    height: var(--btn-h-web);
    padding: 0 20px;
    border: 0;
    border-radius: var(--radius-full);
    font-size: 15px;
    line-height: 20px;
    font-weight: 600;
    letter-spacing: 0.01em;
    white-space: nowrap;
    cursor: pointer;
    background: var(--image-button);
    color: var(--on-image);
  }
  .list-btn > * {
    position: relative;
  }
  .list-btn::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .list-btn:hover::before {
    opacity: var(--state-hover);
  }
  .list-btn:active::before {
    opacity: var(--state-pressed);
  }
  @media (min-width: 600px) {
    .media::after {
      -webkit-mask-image: linear-gradient(90deg, #000 760px, rgba(0, 0, 0, 0.35) 100%);
      mask-image: linear-gradient(90deg, #000 760px, rgba(0, 0, 0, 0.35) 100%);
    }
    .title {
      max-width: 720px;
    }
  }
  @media (max-width: 599px) {
    .banner {
      height: auto;
      aspect-ratio: 4 / 5;
      padding: 0;
    }
    .shuffle {
      top: 12px;
      right: 12px;
      --ibtn-web: 44px;
    }
    .content {
      gap: 6px;
      padding: 0 16px 16px;
    }
    .title {
      font-size: 30px;
      line-height: 38px;
    }
    .ov {
      font-size: 14px;
      line-height: 20px;
      max-width: none;
    }
    .acts {
      --btn-h-web: 44px;
      gap: 10px;
      width: 100%;
      margin-top: 6px;
    }
    .acts :global(.btn),
    .list-btn {
      flex: 1;
      min-width: 0;
    }
  }
</style>
