<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- An item's page, /item/{id}: a film, a series, a collection or a home
     video (docs/18-web-interface.md, section 5). It draws at once from what
     this tab has, a detail fetched before or the card that was opened, and
     in full when the detail arrives (D36). A season's or an episode's id
     opens its series with its season chosen (D30). -->
<script lang="ts">
  import { untrack } from 'svelte'
  import Film from './Film.svelte'
  import Series from './Series.svelte'
  import Collection from './Collection.svelte'
  import NotFound from '../NotFound.svelte'
  import Banner from '../../components/Banner.svelte'
  import { api, ApiError, type Detail } from '../../lib/api.ts'
  import { href } from '../../lib/cards.ts'
  import { keep, recall } from '../../lib/details.ts'
  import { marks, register, seen } from '../../lib/marks.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { pageName } from '../../lib/title.svelte.ts'

  let { id }: { id: number } = $props()
  const token = $derived(session.current?.token ?? '')

  let detail = $state<Detail | null>(null)
  let full = $state(false)
  let missing = $state(false)
  let failed = $state(false)
  let n = 0

  async function load() {
    const mine = ++n
    const t = token
    try {
      const d = await api.item(t, id)
      if (mine !== n) return
      if (d.type === 'episode' || d.type === 'season') {
        here.go(href(d), { replace: true })
        return
      }
      keep(t, d)
      detail = d
      full = true
      failed = false
    } catch (e) {
      if (mine !== n) return
      if (e instanceof ApiError && e.status === 404) missing = true
      else if (!full) failed = true
    }
  }

  $effect(() => {
    if (!token) return
    untrack(() => {
      const k = recall(token, id)
      const c = seen(id)
      if (k) {
        detail = k
        full = true
      } else if (c && c.type !== 'episode' && c.type !== 'season') {
        detail = $state.snapshot(c) as Detail
      }
      load()
    })
  })

  // A mark made here or from a menu changes counts and what plays next.
  let changed = marks.changed
  $effect(() => {
    if (marks.changed === changed) return
    changed = marks.changed
    untrack(load)
  })

  // The page's own detail changes with every mark at once.
  $effect(() => {
    if (detail) return register(detail)
  })

  $effect(() => {
    pageName.text = detail?.title ?? ''
  })
</script>

{#if missing}
  <NotFound />
{:else if failed && !detail}
  <Banner kind="error" action="Try again" onaction={load}>This page could not be loaded.</Banner>
{:else if detail}
  {#if detail.type === 'series'}
    <Series {detail} {full} {token} />
  {:else if detail.type === 'collection'}
    <Collection {detail} {full} {token} />
  {:else}
    <Film {detail} {full} {token} />
  {/if}
{/if}
