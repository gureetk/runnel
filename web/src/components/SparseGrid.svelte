<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A grid of every item of a list, in pages of 100 asked for as they come
     into view: an item not yet loaded is a box of the right shape, so the
     page has its full height at once and a jump to any place, such as a
     letter, needs only that place's page. -->
<script lang="ts">
  import Card from './Card.svelte'
  import type { Card as CardT, ItemsPage } from '../lib/api.ts'
  import type { Context } from '../lib/cards.ts'
  import { arrows } from '../lib/arrows.ts'

  const pageSize = 100

  let {
    total,
    first,
    load,
    shape = 'poster',
    ctx = 'grid',
    label,
    onfirst = $bindable(0),
    grid = $bindable(),
  }: {
    total: number
    first: CardT[]
    load: (offset: number, limit: number) => Promise<ItemsPage>
    shape?: 'poster' | 'wide'
    ctx?: Context
    label: string
    onfirst?: number
    grid?: HTMLElement
  } = $props()

  // The items by their place in the list; a hole is not loaded yet.
  let slots = $state<(CardT | undefined)[]>([])
  const asked = new Set<number>()

  $effect.pre(() => {
    const s: (CardT | undefined)[] = new Array(total)
    first.forEach((c, i) => (s[i] = c))
    slots = s
    asked.clear()
    asked.add(0)
  })

  async function page(n: number) {
    if (asked.has(n)) return
    asked.add(n)
    try {
      const r = await load(n * pageSize, pageSize)
      r.items.forEach((c, i) => {
        if (n * pageSize + i < slots.length) slots[n * pageSize + i] = c
      })
    } catch {
      asked.delete(n)
    }
  }

  // Ask for a hole's page when it comes near the screen. The observer is
  // made by the first hole: a hole's action runs before the component's
  // effects, so an observer made in one would miss every hole drawn with the
  // grid.
  let io: IntersectionObserver | undefined
  function observer(): IntersectionObserver {
    return (io ??= new IntersectionObserver(
      (es) => {
        for (const e of es) if (e.isIntersecting) page(Math.floor(Number((e.target as HTMLElement).dataset.slot) / pageSize))
      },
      { rootMargin: '600px 0px' },
    ))
  }
  $effect(() => () => io?.disconnect())

  function hole(node: HTMLElement) {
    observer().observe(node)
    return { destroy: () => io?.unobserve(node) }
  }

  // Where the screen is in the list, for the letter column.
  function seen() {
    if (!grid || !grid.children.length) return
    const kids = grid.children
    let lo = 0
    let hi = kids.length - 1
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if ((kids[mid] as HTMLElement).getBoundingClientRect().bottom < 80) lo = mid + 1
      else hi = mid
    }
    // The last place of the first line on screen: after a jump to a letter
    // that line holds the letter's first title.
    const top = (kids[lo] as HTMLElement).getBoundingClientRect().top
    let end = lo
    while (end + 1 < kids.length && Math.abs((kids[end + 1] as HTMLElement).getBoundingClientRect().top - top) < 1) end++
    onfirst = end
  }

  // scrollTo brings a place into view, as a letter of the column asks.
  export function scrollTo(i: number) {
    const el = grid?.children[i] as HTMLElement | undefined
    if (!el) return
    el.scrollIntoView({ block: 'start' })
    page(Math.floor(i / pageSize))
    requestAnimationFrame(() => {
      el.querySelector<HTMLElement>('[data-card]')?.focus({ preventScroll: true })
      seen()
    })
  }
</script>

<svelte:window onscroll={seen} />

<ul class="grid {shape}" aria-label={label} bind:this={grid} use:arrows={{ grid: true }}>
  {#each slots as c, i (i)}
    <li data-slot={i}>
      {#if c}
        <Card card={c} {shape} {ctx} sizes={shape === 'wide' ? '320px' : '180px'} />
      {:else}
        <span class="hole {shape}" data-slot={i} use:hole aria-hidden="true"></span>
      {/if}
    </li>
  {/each}
</ul>

<style>
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 28px 20px;
    flex: 1;
    min-width: 0;
  }
  .grid.wide {
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  }
  li {
    min-width: 0;
  }
  .hole {
    display: block;
    border-radius: var(--radius-s);
    background: var(--surface-2);
    aspect-ratio: 2 / 3;
    /* the height of a card's two lines under its picture */
    margin-bottom: 56px;
  }
  .hole.wide {
    aspect-ratio: 16 / 9;
  }
  @media (max-width: 599px) {
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 10px;
    }
    .grid.wide {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
