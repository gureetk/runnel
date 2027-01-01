<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One item of Review and match: what was read from its name, the
     candidates TMDB offers, a search of one's own, a match by TMDB id, and
     leaving it unmatched; for an episode without a number, leaving it as it
     is (docs/04-api.md, section 8.4). A series that waits though it is
     matched begins from the match it has, and from its episodes that TMDB
     does not list where it waits for those. -->
<script lang="ts">
  import { onMount } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Status from '../../components/Status.svelte'
  import FindMatch from './FindMatch.svelte'
  import MatchDialog from './MatchDialog.svelte'
  import Unlisted from './Unlisted.svelte'
  import { api, ApiError, type MatchChoice, type MatchNow, type ReviewItem } from '../../lib/api.ts'
  import { choiceOf, handMade, kindName, matchProblem, notListed, pill, why, type Choice } from '../../lib/reviewadmin.ts'
  import { here } from '../../lib/location.svelte.ts'

  let {
    item,
    token,
    onmatched,
    onleft,
  }: {
    item: ReviewItem
    token: string
    // The item left the list: what to say, and the match by hand that it
    // had before, which Undo puts back; without one, Undo forgets the match.
    onmatched: (item: ReviewItem, label: string, before: MatchChoice | null) => void
    // Episodes that TMDB does not list were left as they are: what to say,
    // and which, so that Undo puts back those.
    onleft: (item: ReviewItem, label: string, ids: number[]) => void
  } = $props()

  const p = $derived(pill(item.state))
  let problem = $state('')
  let busy = $state(false)
  let series = $state<Choice | null>(null)
  let seriesOpen = $state(false)
  // The match of an item that waits though it has one.
  let current = $state<MatchNow | null>(null)
  let asked: Promise<unknown> | undefined
  const unlisted = $derived(item.type === 'series' && notListed(item.why))
  // Another title is looked for only when asked, where the series waits for
  // its episodes alone.
  let finding = $state(false)
  const find = $derived(finding || !unlisted || !!item.why.stray)
  function askMatch() {
    asked = api.matchNow(token, item.id).then((m) => (current = m))
    return asked
  }
  onMount(() => {
    if (item.type !== 'episode' && (notListed(item.why) || item.why.stray)) askMatch().catch(() => {})
  })

  // Changing how it is numbered: the dialog on the match it has.
  async function renumber() {
    if (busy) return
    problem = ''
    try {
      await asked?.catch(() => {})
      if (!current) await askMatch()
      series = current && choiceOf(current)
      seriesOpen = !!series
      if (!series) problem = 'This series has no match to change any more.'
    } catch (e) {
      problem = matchProblem(e)
    }
  }

  async function choose(c: Choice) {
    if (item.type === 'series') {
      await asked?.catch(() => {})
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
    {#if unlisted}
      <Unlisted {item} {token} onchange={renumber} onleft={(label, ids) => onleft(item, label, ids)}>
        {#snippet more()}
          <Button variant="text" onclick={() => here.go(`/item/${item.id}`)}>Open the series</Button>
          {#if !find}<Button variant="text" onclick={() => (finding = true)}>Match it to another title</Button>{/if}
        {/snippet}
      </Unlisted>
      {#if find}<h3 class="t-title-m other">{item.why.stray ? 'Its match' : 'Another title'}</h3>
      {:else if problem}<Banner kind="error">{problem}</Banner>{/if}
    {/if}
    {#if find}
      <FindMatch {item} {token} {busy} focus={finding} bind:problem current={current?.value} onchoose={choose}>
        {#snippet more()}<Button variant="text" {busy} onclick={leave}>Leave it unmatched</Button>{/snippet}
      </FindMatch>
    {/if}
  {/if}
</article>

{#if series}
  {#key series.id}
    <MatchDialog bind:open={seriesOpen} {item} choice={series} {current} find={!find} {token} onmatched={(label) => onmatched(item, label, handMade(current))} />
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
  p,
  h3 {
    margin: 0;
  }
  .other {
    margin-top: var(--space-4);
  }
  .ink2 {
    color: var(--ink-2);
  }
  .path {
    overflow-wrap: anywhere;
    color: var(--ink-2);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
</style>
