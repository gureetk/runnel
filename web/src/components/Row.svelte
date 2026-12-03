<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A row of cards under a heading, with "See all" at its end. It scrolls
     sideways; with a pointer, round buttons at its ends scroll it a page at a
     time; with the keyboard, the arrows move from card to card. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from './Icon.svelte'
  import IconButton from './IconButton.svelte'
  import { chevL, chevR } from '../lib/icons.ts'
  import { arrows } from '../lib/arrows.ts'

  let { title, id, all, children }: { title: string; id: string; all?: string; children: Snippet } = $props()

  let list = $state<HTMLElement>()
  let start = $state(true)
  let end = $state(true)

  function edges() {
    if (!list) return
    start = list.scrollLeft <= 1
    end = list.scrollLeft + list.clientWidth >= list.scrollWidth - 1
  }

  function page(dir: 1 | -1) {
    list?.scrollBy({ left: dir * list.clientWidth * 0.9, behavior: 'smooth' })
  }

  $effect(() => {
    if (!list) return
    edges()
    const ro = new ResizeObserver(edges)
    ro.observe(list)
    return () => ro.disconnect()
  })
</script>

<section class="row" aria-labelledby={id}>
  <div class="head">
    <h2 class="t-title-m" {id}>{title}</h2>
    {#if all}
      <a class="all" href={all} aria-label="See all: {title}" title="See all"><Icon shape={chevR} size={20} /></a>
    {/if}
  </div>
  <div class="wrap">
    {#if !start}<span class="nav prev"><IconButton icon={chevL} label="Scroll back" onclick={() => page(-1)} /></span>{/if}
    <ul class="items" bind:this={list} onscroll={edges} use:arrows>
      {@render children()}
    </ul>
    {#if !end}<span class="nav next"><IconButton icon={chevR} label="Scroll on" onclick={() => page(1)} /></span>{/if}
  </div>
</section>

<style>
  .row {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
  }
  .all {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--ibtn-web);
    height: var(--ibtn-web);
    border-radius: 50%;
    color: var(--ink);
  }
  .all:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .wrap {
    position: relative;
  }
  .items {
    list-style: none;
    margin: 0;
    /* Room for the focus ring, which the scrolling box would cut. */
    padding: 6px;
    margin: -6px;
    display: flex;
    gap: var(--space-4);
    align-items: flex-start;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    scroll-padding-inline: 6px;
    scrollbar-width: none;
  }
  .items::-webkit-scrollbar {
    display: none;
  }
  .items > :global(li) {
    flex: none;
    scroll-snap-align: start;
  }
  .nav {
    position: absolute;
    z-index: 3;
    top: 30%;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .nav :global(button) {
    background: var(--surface-3);
  }
  .wrap:hover .nav,
  .nav:focus-within {
    opacity: 1;
  }
  .prev {
    left: -12px;
  }
  .next {
    right: -12px;
  }
  @media (hover: none) {
    .nav {
      display: none;
    }
  }
  @media (max-width: 599px) {
    .items {
      gap: var(--space-3);
    }
  }
</style>
