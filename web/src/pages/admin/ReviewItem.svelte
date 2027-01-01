<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One item of Review and match: what was read from its name, the
     candidates TMDB offers, a search of one's own, a match by TMDB id, and
     leaving it unmatched; for an episode without a number, leaving it as it
     is (docs/04-api.md, section 8.4). A series that waits though it is
     matched begins from the match it has. -->
<script lang="ts">
  import { onMount } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Status from '../../components/Status.svelte'
  import FindMatch from './FindMatch.svelte'
  import MatchDialog from './MatchDialog.svelte'
  import { api, ApiError, type MatchChoice, type MatchNow, type ReviewItem } from '../../lib/api.ts'
  import { handMade, kindName, matchProblem, pill, why, type Choice } from '../../lib/reviewadmin.ts'
  import { here } from '../../lib/location.svelte.ts'

  let {
    item,
    token,
    onmatched,
  }: {
    item: ReviewItem
    token: string
    // The item left the list: what to say, and the match by hand that it
    // had before, which Undo puts back; without one, Undo forgets the match.
    onmatched: (item: ReviewItem, label: string, before: MatchChoice | null) => void
  } = $props()

  const p = $derived(pill(item.state))
  let problem = $state('')
  let busy = $state(false)
  let series = $state<Choice | null>(null)
  let seriesOpen = $state(false)
  // The match of an item that waits though it has one.
  let current = $state<MatchNow | null>(null)
  let asked: Promise<unknown> | undefined
  onMount(() => {
    if (item.type !== 'episode' && (item.why.reason === 'unmapped' || item.why.stray))
      asked = api
        .matchNow(token, item.id)
        .then((m) => (current = m))
        .catch(() => {})
  })

  async function choose(c: Choice) {
    if (item.type === 'series') {
      await asked
      series = c
      seriesOpen = true
      return
    }
    if (busy) return
    busy = true
    try {
      await api.match(token, item.id, { provider: 'tmdb', value: c.id })
      onmatched(item, `${item.title} matched to ${c.title || `TMDB ${c.id}`}`, handMade(current))
    } catch (e) {
      problem = e instanceof ApiError && e.status === 400 ? `TMDB has no film with the id ${c.id}.` : matchProblem(e)
    } finally {
      busy = false
    }
  }

  async function leave() {
    if (busy) return
    busy = true
    try {
      await api.match(token, item.id, { provider: 'none' })
      onmatched(item, item.type === 'episode' ? `${item.title} left as it is` : `${item.title} left unmatched`, handMade(current))
    } catch (e) {
      problem = matchProblem(e)
    } finally {
      busy = false
    }
  }
</script>

<article class="item" aria-labelledby="item-h">
  <div class="top">
    <h2 class="t-title-l" id="item-h" tabindex="-1">{item.title}{item.year ? ` (${item.year})` : ''}</h2>
    <Status kind={p.tone}>{p.label}</Status>
  </div>
  <p class="t-body-m ink2">{kindName(item.type)} · {item.library} · {why(item.why)}</p>
  <p class="t-body-m path">{item.path}</p>
  {#if item.why.same_as}
    {@const other = item.why.same_as}
    <p class="t-body-l same">
      It has the id of another series of this library, <a href="/item/{other.id}">{other.title}</a>, in
      <span class="path">{other.path}</span>. If one of the two is another series, match that one to the right one. If both are right, they can stay
      as they are. Matching this one to the same series by hand takes it off the list; in an anime library that also ends its numbering by the anime
      files, so look at how its files map before you confirm it.
    </p>
  {/if}

  {#if item.type === 'episode'}
    <p class="t-body-l">
      An episode of {item.series_title ?? 'its series'}{item.season ? `, in season ${item.season}` : ''}, whose name gives no number. It plays in its
      series, after the numbered episodes. Rename the file to give it a number, or leave it as it is.
    </p>
    {#if problem}<Banner kind="error">{problem}</Banner>{/if}
    <div class="foot">
      <Button {busy} onclick={leave}>Leave it as it is</Button>
      {#if item.series_id}<Button variant="text" onclick={() => here.go(`/item/${item.series_id}`)}>Open the series</Button>{/if}
    </div>
  {:else}
    <FindMatch {item} {token} {busy} bind:problem current={current?.value} onchoose={choose}>
      {#snippet more()}<Button variant="text" {busy} onclick={leave}>Leave it unmatched</Button>{/snippet}
    </FindMatch>
  {/if}
</article>

{#if series}
  {#key series.id}
    <MatchDialog bind:open={seriesOpen} {item} choice={series} {current} {token} onmatched={(label) => onmatched(item, label, handMade(current))} />
  {/key}
{/if}

<style>
  .item {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
  }
  .top {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    flex-wrap: wrap;
  }
  h2 {
    margin: 0;
    outline: none;
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .path {
    overflow-wrap: anywhere;
    color: var(--ink-2);
  }
  .same a {
    color: var(--primary);
  }
  .same a:focus-visible {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: var(--focus-web-gap);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
</style>
