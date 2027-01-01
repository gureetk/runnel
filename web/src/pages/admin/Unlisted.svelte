<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The episodes of a matched series that TMDB does not list: which they
     are, with their files, changing how the series is numbered, and leaving
     them as they are (docs/04-api.md, section 8.4;
     docs/06-library-and-metadata.md, section 6.8). -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import { api, type ReviewItem, type UnlistedEpisode } from '../../lib/api.ts'
  import { episodes, matchProblem, unlistedLine } from '../../lib/reviewadmin.ts'

  let {
    item,
    token,
    busy = false,
    onchange,
    onleft,
    more,
  }: {
    item: ReviewItem
    token: string
    busy?: boolean
    onchange: () => void
    // They were left as they are: what to say, and which.
    onleft: (label: string, ids: number[]) => void
    more?: Snippet
  } = $props()

  // So many are shown before Show all.
  const first = 12
  let all = $state(false)
  let listed = $state<UnlistedEpisode[] | null>(null)
  let problem = $state('')
  let leaving = $state(false)
  let rest = $state<HTMLElement>()

  // The list is asked for again when the review list is.
  $effect(() => {
    let gone = false
    api
      .unlisted(token, item.id)
      .then((r) => {
        if (gone) return
        listed = r.episodes
        problem = ''
      })
      .catch((e) => {
        if (!gone) problem = matchProblem(e)
      })
    return () => (gone = true)
  })
  const waiting = $derived(listed?.filter((e) => !e.left) ?? [])
  const left = $derived((listed?.length ?? 0) - waiting.length)
  const shown = $derived(all || waiting.length <= first + 1 ? waiting : waiting.slice(0, first))

  async function leave() {
    if (leaving || busy) return
    leaving = true
    problem = ''
    try {
      // Those shown, and not one that came since.
      const ids = waiting.map((e) => e.id)
      const r = await api.leaveUnlisted(token, item.id, true, ids)
      listed = listed?.map((e) => (ids.includes(e.id) ? { ...e, left: true } : e)) ?? null
      onleft(`${episodes(ids.length)} of ${item.title} left as ${ids.length === 1 ? 'it is' : 'they are'}`, r.episodes)
    } catch (e) {
      problem = matchProblem(e)
    } finally {
      leaving = false
    }
  }

  function showAll() {
    all = true
    // The button goes: the focus stays with the list.
    rest?.focus()
  }
</script>

<section aria-labelledby="unlisted-h">
  <h3 class="t-title-m" id="unlisted-h">{waiting.length === 1 ? 'An episode' : 'Episodes'} that TMDB does not list</h3>
  {#if waiting.length}
    <p class="t-body-l">
      {waiting.length === 1 ? 'It plays, but it has no title and no details.' : 'They play, but they have no titles and no details.'} TMDB may number this series
      another way than these files, or not have {waiting.length === 1 ? 'it' : 'them'} yet.
    </p>
    <ul class="t-body-m tnum" aria-labelledby="unlisted-h" bind:this={rest} tabindex="-1">
      {#each shown as e (e.id)}
        {@const line = unlistedLine(e)}
        <li><span class="no">{line.number}</span><span class="file" title={e.path}>{line.file}</span></li>
      {/each}
    </ul>
    {#if shown.length < waiting.length}
      <div><Button variant="text" onclick={showAll}>Show all {waiting.length}</Button></div>
    {/if}
  {:else if listed === null && !problem}
    <p class="t-body-m ink2">Looking…</p>
  {:else if !problem && !left}
    <p class="t-body-l">Some of its files do not map to TMDB's episodes. Which ones is shown here once its details have been fetched.</p>
  {/if}
  {#if left}<p class="t-body-m ink2">{episodes(left)} more {left === 1 ? 'was' : 'were'} left as {left === 1 ? 'it is' : 'they are'}.</p>{/if}
  {#if problem}<Banner kind="error">{problem}</Banner>{/if}
  <div class="foot">
    <Button variant="primary" {busy} onclick={onchange}>Change numbering</Button>
    {#if waiting.length}<Button busy={leaving} onclick={leave}>Leave {waiting.length === 1 ? 'it as it is' : 'them as they are'}</Button>{/if}
    {#if more}{@render more()}{/if}
  </div>
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
  }
  h3,
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-s);
    background: var(--surface-1);
    outline: none;
  }
  li {
    display: flex;
    gap: var(--space-4);
    padding: var(--space-2) 0;
  }
  .no {
    flex: none;
    min-width: 5.5em;
    font-weight: 500;
  }
  .file {
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--ink-2);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
