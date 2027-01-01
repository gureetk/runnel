<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Finding what a film or a series is at TMDB: a search, which begins from
     its own title and year, the candidates best first, and its TMDB id
     typed in. Review and match shows it for an item that waits, and the
     match dialog when a match is changed (docs/04-api.md, section 8.4). -->
<script lang="ts">
  import { onMount, type Snippet } from 'svelte'
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, type Candidate, type ReviewItem } from '../../lib/api.ts'
  import { kindName, matchProblem, score, type Choice } from '../../lib/reviewadmin.ts'

  let {
    item,
    token,
    busy = false,
    problem = $bindable(''),
    action = 'Match',
    focus = false,
    current = null,
    onchoose,
    more,
  }: {
    item: Pick<ReviewItem, 'id' | 'type'>
    token: string
    busy?: boolean
    // What went wrong, in the search or in what was done with the choice.
    problem?: string
    // What the button of a candidate says.
    action?: string
    // Whether the focus begins in the search.
    focus?: boolean
    // The TMDB id the item is matched to already.
    current?: string | null
    onchoose: (c: Choice) => void
    // What else can be done with the item, beside Match by TMDB id.
    more?: Snippet
  } = $props()

  let q = $state('')
  let year = $state('')
  let candidates = $state<Candidate[] | null>(null)
  let searching = $state(false)
  let byId = $state(false)
  let tmdbId = $state('')
  let idError = $state('')
  let title = $state<HTMLInputElement>()
  let asked = 0

  // The item's own search first: its title and year as its name gave them.
  async function search(own = false) {
    const mine = ++asked
    searching = true
    problem = ''
    try {
      const r = own ? await api.candidates(token, item.id, q.trim() || undefined, year.trim()) : await api.candidates(token, item.id)
      if (mine !== asked) return
      candidates = r.candidates
      if (!own) {
        q = r.query
        year = r.year === null ? '' : String(r.year)
      }
    } catch (e) {
      if (mine !== asked) return
      candidates = []
      problem = matchProblem(e)
    } finally {
      if (mine === asked) searching = false
    }
  }
  onMount(() => {
    if (focus) title?.focus()
    search()
  })

  function matchById() {
    idError = ''
    const id = tmdbId.trim()
    if (!/^[1-9][0-9]{0,9}$/.test(id)) return (idError = `A TMDB id is a number, as in its address: themoviedb.org/${item.type === 'series' ? 'tv' : 'movie'}/402.`)
    byId = false
    onchoose({ id, title: '', year: null, poster: null })
  }
</script>

<form
  class="search"
  onsubmit={(e) => {
    e.preventDefault()
    search(true)
  }}
>
  <TextField label="Title" bind:value={q} bind:input={title} autocomplete="off" />
  <TextField label="Year" bind:value={year} width="120px" autocomplete="off" />
  <Button type="submit" busy={searching}>Search</Button>
</form>

{#if problem}<Banner kind="error">{problem}</Banner>{/if}
{#if candidates === null}
  <p class="t-body-m ink2">Asking TMDB…</p>
{:else if candidates.length}
  <ul class="candidates" aria-label="Candidates">
    {#each candidates as c, i (c.id)}
      <li class:best={i === 0}>
        {#if c.poster}<img src={c.poster} alt="" width="92" height="138" loading="lazy" />{:else}<span class="poster"></span>{/if}
        <span class="two">
          <span class="t-title-s">{c.title}</span>
          <span class="t-body-m ink2 tnum">{c.year ?? 'No year'} · {kindName(item.type)} · TMDB {c.id}</span>
          {#if c.original_title && c.original_title !== c.title}<span class="t-body-m ink2">{c.original_title}</span>{/if}
          <span class="t-body-m tnum">Score {score(c.score)}{c.id === current ? ' · Matched now' : ''}</span>
        </span>
        <Button variant={i === 0 ? 'primary' : 'tonal'} {busy} onclick={() => onchoose(c)}>{action}</Button>
      </li>
    {/each}
  </ul>
{:else if !problem}
  <p class="t-body-m ink2">TMDB found nothing for this. Search with other words, or match it by its TMDB id.</p>
{/if}

<div class="foot">
  <Button
    variant="text"
    onclick={() => {
      tmdbId = ''
      idError = ''
      byId = true
    }}>Match by TMDB id</Button
  >
  {#if more}{@render more()}{/if}
</div>

<Dialog bind:open={byId} title="Match by TMDB id">
  <TextField label="TMDB id" bind:value={tmdbId} autocomplete="off" help="The number in its address at TMDB." error={idError} />
  {#snippet actions()}
    <Button variant="text" onclick={() => (byId = false)}>Cancel</Button>
    <Button variant="primary" onclick={matchById}>{item.type === 'series' || action !== 'Match' ? 'Continue' : 'Match'}</Button>
  {/snippet}
</Dialog>

<style>
  /* Its parts are laid out by what shows it, a column. */
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .search {
    display: flex;
    align-items: flex-start;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin-top: var(--space-3);
  }
  .search :global(.field:first-child) {
    flex: 1 1 220px;
  }
  .search :global(.btn) {
    margin-top: 6px;
  }
  .candidates {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), 1fr));
    gap: var(--space-3);
  }
  .candidates li {
    display: grid;
    grid-template-columns: 92px minmax(0, 1fr);
    grid-template-rows: 1fr auto;
    column-gap: var(--space-4);
    row-gap: var(--space-2);
    padding: var(--space-3);
    border-radius: var(--radius-m);
    background: var(--surface-1);
    box-shadow: inset 0 0 0 1px var(--outline-2);
  }
  .candidates li.best {
    box-shadow: inset 0 0 0 2px var(--primary);
  }
  img,
  .poster {
    grid-row: 1 / 3;
    width: 92px;
    height: 138px;
    border-radius: var(--radius-xs);
    background: var(--surface-3);
    object-fit: cover;
  }
  .two {
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  .candidates li :global(.btn) {
    justify-self: start;
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
</style>
