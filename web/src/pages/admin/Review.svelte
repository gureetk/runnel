<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Review and match, for admins: the films and series that are unmatched
     or not sure, the series with episodes that TMDB does not list, and the
     episodes without a number, on the left; the one chosen on the right, with its candidates. Matching takes it off the
     list at once, with Undo, and moves on to the next (docs/04-api.md,
     section 8.4; docs/18-web-interface.md, section 5). Which ones are
     listed, and which is chosen, are in the address. -->
<script lang="ts">
  import { tick } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import ChoiceChips from '../../components/ChoiceChips.svelte'
  import EmptyState from '../../components/EmptyState.svelte'
  import Icon from '../../components/Icon.svelte'
  import Status from '../../components/Status.svelte'
  import ReviewItemPane from './ReviewItem.svelte'
  import { api, type MatchChoice, type ReviewItem } from '../../lib/api.ts'
  import { n } from '../../lib/admin.ts'
  import { kindName, pill, why } from '../../lib/reviewadmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { pageName } from '../../lib/title.svelte.ts'
  import { back } from '../../lib/icons.ts'

  let { id, oncounts }: { id: number; oncounts?: () => void } = $props()

  const token = $derived(session.current?.token ?? '')
  const raw = $derived(here.query.get('state') ?? '')
  const filter = $derived<'' | 'unmatched' | 'review'>(raw === 'unmatched' || raw === 'review' ? raw : '')
  let items = $state<ReviewItem[] | null>(null)
  let counts = $state({ unmatched: 0, review: 0 })
  let next = $state<string | null>(null)
  let failed = $state(false)
  let list = $state<HTMLElement>()

  function load() {
    const t = token
    const f = filter
    if (!t) return
    api
      .review(t, f || undefined)
      .then((r) => {
        if (f !== filter) return
        items = r.items
        counts = r.counts
        next = r.next
        failed = false
      })
      .catch(() => (failed = true))
  }
  $effect(() => {
    void filter
    load()
  })

  async function more() {
    if (!next) return
    const r = await api.review(token, filter || undefined, next).catch(() => null)
    if (!r) return snack.show('More could not be loaded. Try again.')
    items = [...(items ?? []), ...r.items]
    next = r.next
  }

  const selected = $derived(items?.find((i) => i.id === id) ?? null)
  $effect(() => {
    pageName.text = selected ? `${selected.title} · Review and match` : 'Review and match'
  })

  // Where the list is hidden once one is chosen, the focus goes to the one
  // chosen, so that it is not left on a link no longer shown.
  $effect(() => {
    if (id && selected && matchMedia('(max-width: 899px)').matches) tick().then(() => document.getElementById('item-h')?.focus())
  })

  const query = $derived(filter ? `?state=${filter}` : '')
  const href = (i: ReviewItem) => `/server/review/${i.id}${query}`
  const chips = $derived([
    { value: '', label: `All · ${n(counts.unmatched + counts.review)}` },
    { value: 'unmatched', label: `Unmatched · ${n(counts.unmatched)}` },
    { value: 'review', label: `Not sure · ${n(counts.review)}` },
  ])
  function show(v: string) {
    here.go(`/server/review${v ? `?state=${v}` : ''}`, { replace: true })
  }

  // Matched, left unmatched or left as it is: off the list at once, Undo in
  // the snackbar, and on to the next one, which gets the focus.
  async function matched(item: ReviewItem, label: string, before: MatchChoice | null) {
    const t = token
    // A match put back is on the list again once its folder is built and
    // its details are there, in the background, and so is one forgotten
    // that Runnel then makes again.
    await off(
      item,
      label,
      () => (before ? api.match(t, item.id, before) : api.forgetMatch(t, item.id)),
      before ? `${item.title} is matched as it was` : `${item.title} is waiting again`,
      [0, 2, 5, 10],
    )
  }

  // Its episodes that TMDB does not list were left as they are, which
  // takes it off the list unless it waits for something else too.
  async function left(item: ReviewItem, label: string, ids: number[]) {
    const t = token
    const undo = () => api.leaveUnlisted(t, item.id, false, ids)
    if (!item.why.stray && !item.why.same_as) return off(item, label, undo, `${item.title} is waiting again`, [0])
    load()
    // The button that did it goes with the episodes.
    document.getElementById('item-h')?.focus()
    snack.show(label, { label: 'Undo', run: () => undoing(undo, `${item.title} is waiting again`, [0]) })
  }

  // undoing undoes, says so, and asks for the list again after as many
  // seconds.
  function undoing(undo: () => Promise<unknown>, said: string, again: number[]) {
    undo()
      .then(() => {
        snack.show(said)
        for (const s of again)
          setTimeout(() => {
            load()
            oncounts?.()
          }, s * 1000)
      })
      .catch(() => snack.show('That did not work. Try again.'))
  }

  async function off(item: ReviewItem, label: string, undo: () => Promise<unknown>, said: string, again: number[]) {
    const all = items ?? []
    const at = all.findIndex((i) => i.id === item.id)
    const rest = all.filter((i) => i.id !== item.id)
    const following = rest[at] ?? rest[at - 1] ?? null
    items = rest
    counts = { ...counts, [item.state]: Math.max(0, counts[item.state] - 1) }
    oncounts?.()
    snack.show(label, { label: 'Undo', run: () => undoing(undo, said, again) })
    if (following) {
      here.go(href(following), { replace: true })
      await tick()
      list?.querySelector<HTMLElement>(`a[href="${href(following)}"]`)?.focus()
    } else here.go(`/server/review${query}`, { replace: true })
  }
</script>

<div class="head" class:picked={!!id}>
  <h1 class="t-headline" tabindex="-1">Review and match</h1>
  <p class="t-body-l ink2">Films and series that could not be matched, or not surely, series with episodes that TMDB does not list, and episodes whose names give no number.</p>
  <ChoiceChips label="Show" options={chips} value={filter} onchange={show} />
</div>

{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>The review list could not be read.</Banner></div>
{/if}

{#if items && !items.length && !id}
  <EmptyState title="Nothing to review" heading="h2">No film, series or episode waits for you.</EmptyState>
{:else if items}
  <div class="panes" class:picked={!!id}>
    <nav class="list" aria-label="Waiting" bind:this={list} data-keep-focus>
      <ul>
        {#each items as i (i.id)}
          {@const p = pill(i.state)}
          <li>
            <a href={href(i)} aria-current={i.id === id ? 'true' : undefined}>
              <span class="two">
                <span class="t-title-s">{i.title}{i.year ? ` (${i.year})` : ''}</span>
                <span class="t-body-m ink2">{kindName(i.type)} · {i.library}</span>
                <span class="t-body-m ink2">{why(i.why)}</span>
              </span>
              <Status kind={p.tone}>{p.label}</Status>
            </a>
          </li>
        {/each}
      </ul>
      {#if next}<div class="more"><Button onclick={more}>Show more</Button></div>{/if}
    </nav>
    <div class="pane" data-keep-focus>
      {#if id}
        <div class="back"><Button variant="text" onclick={() => here.go(`/server/review${query}`)}><Icon shape={back} size={18} />All waiting</Button></div>
      {/if}
      {#if selected}
        {#key selected.id}
          <ReviewItemPane item={selected} {token} onmatched={matched} onleft={left} />
        {/key}
      {:else if id}
        <p class="t-body-l">This item is not waiting for review: it is matched, or it was left as it is.</p>
        <Button variant="text" onclick={() => here.go(`/item/${id}`)}>Open it</Button>
      {:else}
        <p class="t-body-l ink2 choose">Choose one on the left to match it.</p>
      {/if}
    </div>
  </div>
{/if}

<style>
  .head {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    margin-bottom: var(--space-6);
  }
  h1 {
    margin: 0;
    outline: none;
  }
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .banner {
    margin-bottom: var(--space-5);
  }
  .panes {
    display: grid;
    grid-template-columns: 400px minmax(0, 1fr);
    gap: var(--space-6);
    align-items: start;
  }
  .list {
    border-radius: var(--radius-m);
    background: var(--surface-1);
    padding: var(--space-2);
    max-height: calc(100vh - 220px);
    overflow-y: auto;
    position: sticky;
    top: var(--space-4);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  a {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--space-3);
    padding: var(--space-3) var(--space-4);
    border-radius: var(--radius-s);
    color: var(--ink);
    text-decoration: none;
  }
  a:hover {
    background: var(--surface-2);
  }
  a[aria-current] {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  a:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: calc(-1 * var(--focus-web));
  }
  .two {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  a[aria-current] .ink2 {
    color: inherit;
  }
  .more {
    padding: var(--space-3);
  }
  .back {
    display: none;
    margin: 0 0 var(--space-3) calc(-1 * var(--space-3));
  }
  .choose {
    padding-top: var(--space-4);
  }
  /* One pane at a time: the list, or the one chosen with a way back. */
  @media (max-width: 899px) {
    .panes {
      grid-template-columns: minmax(0, 1fr);
    }
    .list {
      position: static;
      max-height: none;
    }
    .panes.picked .list,
    .panes:not(.picked) .pane,
    .head.picked p,
    .head.picked :global([role='radiogroup']) {
      display: none;
    }
    .back {
      display: block;
    }
  }
</style>
