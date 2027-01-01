<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One item of Review and match: what was read from its name, the
     candidates TMDB offers, a search of one's own, a match by TMDB id, and
     leaving it unmatched; for an episode without a number, leaving it as it
     is (docs/04-api.md, section 8.4). -->
<script lang="ts">
  import Banner from '../../components/Banner.svelte'
  import Button from '../../components/Button.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import Status from '../../components/Status.svelte'
  import TextField from '../../components/TextField.svelte'
  import MatchSeries from './MatchSeries.svelte'
  import { api, ApiError, type Candidate, type ReviewItem } from '../../lib/api.ts'
  import { kindName, pill, score, why } from '../../lib/reviewadmin.ts'
  import { here } from '../../lib/location.svelte.ts'

  let {
    item,
    token,
    onmatched,
  }: {
    item: ReviewItem
    token: string
    // The item left the list: what to say, and whether a match can be
    // undone by forgetting it.
    onmatched: (item: ReviewItem, label: string) => void
  } = $props()

  const p = $derived(pill(item.state))
  let q = $state('')
  let year = $state('')
  let candidates = $state<Candidate[] | null>(null)
  let problem = $state('')
  let searching = $state(false)
  let busy = $state(false)
  let series = $state<Pick<Candidate, 'id' | 'title' | 'year' | 'poster'> | null>(null)
  let seriesOpen = $state(false)
  let byId = $state(false)
  let tmdbId = $state('')
  let idError = $state('')

  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.code === 'no_key') return 'There is no metadata key: matching needs one. Set it in About.'
      if (e.code === 'upstream') return 'TMDB cannot be asked right now. Try again.'
      if (e.status === 404) return 'This item is not there any more.'
      if (e.status === 0) return "Can't reach the server. Try again."
      return e.message
    }
    return String(e)
  }

  // The item's own search first: its title and year as its name gave them.
  async function search(own = false) {
    if (item.type === 'episode') return
    searching = true
    problem = ''
    try {
      const r = own ? await api.candidates(token, item.id, q.trim() || undefined, year.trim()) : await api.candidates(token, item.id)
      candidates = r.candidates
      if (!own) {
        q = r.query
        year = r.year === null ? '' : String(r.year)
      }
    } catch (e) {
      candidates = []
      problem = say(e)
    } finally {
      searching = false
    }
  }
  $effect(() => {
    void item.id
    search()
  })

  async function choose(c: Pick<Candidate, 'id' | 'title' | 'year' | 'poster'>) {
    if (item.type === 'series') {
      series = c
      seriesOpen = true
      return
    }
    if (busy) return
    busy = true
    try {
      await api.match(token, item.id, { provider: 'tmdb', value: c.id })
      onmatched(item, `${item.title} matched to ${c.title || `TMDB ${c.id}`}`)
    } catch (e) {
      problem = e instanceof ApiError && e.status === 400 ? `TMDB has no film with the id ${c.id}.` : say(e)
    } finally {
      busy = false
    }
  }

  function matchById() {
    idError = ''
    const id = tmdbId.trim()
    if (!/^[1-9][0-9]{0,9}$/.test(id)) return (idError = 'A TMDB id is a number, as in its address: themoviedb.org/movie/402.')
    byId = false
    choose({ id, title: '', year: null, poster: null })
  }

  async function leave() {
    if (busy) return
    busy = true
    try {
      await api.match(token, item.id, { provider: 'none' })
      onmatched(item, item.type === 'episode' ? `${item.title} left as it is` : `${item.title} left unmatched`)
    } catch (e) {
      problem = say(e)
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
    <form
      class="search"
      onsubmit={(e) => {
        e.preventDefault()
        search(true)
      }}
    >
      <TextField label="Title" bind:value={q} autocomplete="off" />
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
              <span class="t-body-m tnum">Score {score(c.score)}</span>
            </span>
            <Button variant={i === 0 ? 'primary' : 'tonal'} {busy} onclick={() => choose(c)}>Match</Button>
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
      <Button variant="text" {busy} onclick={leave}>Leave it unmatched</Button>
    </div>
  {/if}
</article>

<Dialog bind:open={byId} title="Match by TMDB id">
  <TextField label="TMDB id" bind:value={tmdbId} autocomplete="off" help="The number in its address at TMDB." error={idError} />
  {#snippet actions()}
    <Button variant="text" onclick={() => (byId = false)}>Cancel</Button>
    <Button variant="primary" onclick={matchById}>{item.type === 'series' ? 'Continue' : 'Match'}</Button>
  {/snippet}
</Dialog>

{#if series}
  {#key series.id}
    <MatchSeries bind:open={seriesOpen} {item} candidate={series} {token} onmatched={(label) => onmatched(item, label)} />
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
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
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
