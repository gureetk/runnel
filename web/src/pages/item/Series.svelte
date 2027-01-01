<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A series' page: the top as a film's, with the info chips of the episode
     the main action would play; the season chips with "Mark season 1 as
     played"; the season's episodes; Cast and crew. A series is one page
     (D30): the season chosen is in the address. -->
<script lang="ts">
  import { untrack } from 'svelte'
  import Head from './Head.svelte'
  import Confirm from './Confirm.svelte'
  import MatchIt from './MatchIt.svelte'
  import Bare from './Bare.svelte'
  import Backdrop from '../../components/Backdrop.svelte'
  import Button from '../../components/Button.svelte'
  import ChoiceChips from '../../components/ChoiceChips.svelte'
  import EpisodeItem from '../../components/EpisodeItem.svelte'
  import FileDetails from '../../components/FileDetails.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import Menu, { type MenuItem } from '../../components/Menu.svelte'
  import PersonCard from '../../components/PersonCard.svelte'
  import Row from '../../components/Row.svelte'
  import { api, type Card, type Detail, type MediaFile } from '../../lib/api.ts'
  import { check, listAdd, listOn, play, restart } from '../../lib/icons.ts'
  import { episodeCode, played } from '../../lib/cards.ts'
  import { chips } from '../../lib/facts.ts'
  import { ask as asking, earlier, episodeTitle, facts, mainAction, meta, noDetails, pictureSubtitles, people, seasonChip, type Ask } from '../../lib/item.ts'
  import { ahead } from '../../lib/player/ahead.ts'
  import { play as playItem } from '../../lib/player/go.ts'
  import { picturesOnly, startAt } from '../../lib/player/pick.ts'
  import { marks, setListed, setPlayed } from '../../lib/marks.svelte.ts'
  import { libraries } from '../../lib/libraries.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { count } from '../../lib/words.ts'

  let { detail, full, token }: { detail: Detail; full: boolean; token: string } = $props()

  const seasons = $derived(detail.seasons ?? [])
  const chosen = $derived.by(() => {
    const want = Number(here.query.get('season') ?? NaN)
    return (
      seasons.find((s) => s.season === want) ??
      seasons.find((s) => s.season === detail.resume?.season) ??
      seasons.find((s) => s.season > 0) ??
      seasons[0]
    )
  })

  let episodes = $state<Card[] | null>(null)
  let next = $state<Detail | null>(null)
  let busy = $state<number | 'list' | null>(null)
  let question = $state<(Ask & { run: () => Promise<unknown> }) | null>(null)
  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)
  let open = $state(false)
  let files = $state<MediaFile[] | null>(null)
  let version = $state(0)

  const away = $derived(libraries.away(detail))
  const bare = $derived(noDetails(detail))
  const starts = $derived(next ? startAt(next)?.version.files[0] : undefined)
  const note = $derived(away ? 'The disk holding its files is away.' : picturesOnly(starts) ? pictureSubtitles : undefined)
  const gone = $derived(!detail.available || away)

  // What Play on the episode it resumes will need is asked for as the page
  // opens.
  $effect(() => {
    if (next && token && !away) return ahead(token, next)
  })

  // The first episode of the first season, from its start.
  async function playFirst() {
    const s = seasons.find((s) => s.season > 0) ?? seasons[0]
    if (!s) return
    try {
      const [first] = (await api.items(token, { parent: s.id, limit: 1 })).items
      if (first) playItem(first.id, { fromStart: true })
    } catch {
      snack.show("That didn't work. Try again.")
    }
  }
  const shown = $derived(next ? chips(next.files ?? []) : null)
  function fileDetails() {
    files = next?.files ?? []
    version = 0
    open = true
  }
  const done = $derived(played(detail))
  const listed = $derived(!!detail.listed_at)
  const crew = $derived(full ? people(detail) : [])
  const seasonDone = $derived(!!chosen && chosen.counts.episodes > 0 && chosen.counts.unplayed === 0)
  const seasonName = $derived(chosen ? (chosen.season === 0 ? 'the specials' : `season ${chosen.season}`) : '')

  // The episodes of the season chosen, asked again after every mark. Only
  // the answer to the last question is taken: an older one that arrives
  // late would show a mark made since as undone.
  let askedEpisodes = 0
  async function loadEpisodes(seasonId: number) {
    const mine = ++askedEpisodes
    const all: Card[] = []
    let cursor: string | undefined
    do {
      const r = await api.items(token, { parent: seasonId, limit: 1000, cursor })
      all.push(...r.items)
      cursor = r.next ?? undefined
    } while (cursor)
    if (mine === askedEpisodes && chosen?.id === seasonId) episodes = all
  }

  let shownSeason = 0
  $effect(() => {
    const s = chosen
    void marks.changed
    if (!s || !token) return
    untrack(() => {
      if (shownSeason !== s.id) episodes = null
      shownSeason = s.id
      loadEpisodes(s.id).catch(() => {})
    })
  })

  // The episode the main action would play, for its info chips.
  let askedNext = 0
  $effect(() => {
    const r = detail.resume?.id
    void marks.changed
    if (!r || !token) return
    untrack(() => {
      const mine = ++askedNext
      api
        .item(token, r)
        .then((d) => mine === askedNext && (next = d))
        .catch(() => {})
    })
  })

  function chooseSeason(v: string) {
    const q = new URLSearchParams(here.query)
    q.set('season', v)
    here.go(`/item/${detail.id}?${q}`, { replace: true })
  }

  async function run(what: number | 'list', f: () => Promise<unknown>) {
    busy = what
    try {
      await f()
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      busy = null
    }
  }

  // name is what the snackbar calls an episode: "S1 E5", or its title.
  function name(e: Card): string {
    return e.episode === null || e.episode === undefined ? e.title : episodeCode(e)
  }

  async function details(e: Card) {
    files = null
    version = 0
    open = true
    try {
      files = (await api.item(token, e.id)).files ?? []
    } catch {
      open = false
      snack.show("The file's details could not be loaded.")
    }
  }

  function more(e: Card, ev: MouseEvent) {
    const b = ev.currentTarget as HTMLElement
    const r = b.getBoundingClientRect()
    const before = earlier(episodes ?? [], e.id)
    menu = {
      x: r.right - 220,
      y: r.bottom + 4,
      back: b,
      label: `More for ${episodeTitle(e)}`,
      items: [
        { label: 'Play from the beginning', run: () => playItem(e.id, { fromStart: true }), disabled: !e.available || libraries.away(e) },
        { label: 'File details', run: () => details(e) },
        {
          label: 'Mark earlier episodes as played',
          disabled: !before.length,
          run: () => run(e.id, () => setPlayed(before, true, count(before.length, 'earlier episode', 'earlier episodes'))),
        },
      ],
    }
  }
</script>

{#snippet buttons()}
  <Button variant="primary" disabled={gone || !detail.resume} onclick={() => detail.resume && playItem(detail.resume.id)}>
    <Icon shape={play} size={20} />{mainAction(detail, next)}
  </Button>
  <IconButton
    icon={listed ? listOn : listAdd}
    label={listed ? 'On My list' : 'Add to My list'}
    variant="tonal"
    pressed={listed}
    busy={busy === 'list'}
    onclick={() => run('list', () => setListed(detail.id, !listed))}
  />
  <IconButton
    icon={check}
    label="Mark the series as played"
    variant="tonal"
    pressed={done}
    onclick={() =>
      (question = { ...asking({ type: 'series', title: detail.title, n: detail.counts?.episodes ?? 0 }, !done), run: () => setPlayed(detail.id, !done, detail.title) })}
  />
  <IconButton icon={restart} label="Play from the first episode" variant="tonal" disabled={gone || !seasons.length} onclick={playFirst} />
{/snippet}

{#if !bare}<Backdrop image={detail.images?.backdrop} {away} />{/if}
<div class:over={!bare}>
  {#if bare}
    <Bare {away}>
      <Head title={detail.title} meta={meta(detail)} chips={shown} onchips={fileDetails} {note} warn={away}>
        {#snippet actions()}
          {@render buttons()}
          <MatchIt {detail} {token} />
        {/snippet}
      </Head>
    </Bare>
  {:else}
    <Head
      title={detail.title}
      meta={meta(detail)}
      stars={detail.rating}
      chips={shown}
      onchips={fileDetails}
      {note}
      warn={away}
      overview={detail.overview}
      facts={facts(detail)}
    >
      {#snippet actions()}
        {@render buttons()}
        <MatchIt {detail} {token} />
      {/snippet}
    </Head>
  {/if}

  {#if seasons.length}
    <section class="episodes" aria-labelledby="episodes-h">
      <h2 id="episodes-h" class="vh">Episodes</h2>
      <div class="seasons">
        {#if seasons.length > 1}
          <ChoiceChips
            label="Season"
            options={seasons.map((s) => ({ value: String(s.season), label: seasonChip(s, s.id === chosen?.id) }))}
            value={String(chosen?.season ?? '')}
            onchange={chooseSeason}
          />
        {:else}
          <h3 class="t-title-m one">{chosen ? seasonChip(chosen, true) : ''}</h3>
        {/if}
        {#if chosen}
          <Button
            onclick={() =>
              (question = {
                ...asking({ type: 'season', title: detail.title, n: chosen.counts.episodes, season: chosen.season }, !seasonDone),
                run: () => setPlayed(chosen.id, !seasonDone, seasonName.replace(/^./, (c) => c.toUpperCase())),
              })}
          >
            <Icon shape={check} size={20} />Mark {seasonName} as {seasonDone ? 'unplayed' : 'played'}
          </Button>
        {/if}
      </div>
      {#if episodes}
        <ol class="list">
          {#each episodes as e (e.id)}
            <EpisodeItem
              episode={e}
              busy={busy === e.id}
              ontoggle={() => run(e.id, () => setPlayed(e.id, !played(e), name(e)))}
              onmore={(ev) => more(e, ev)}
            />
          {/each}
        </ol>
      {:else}
        <div class="wait" aria-hidden="true">
          {#each Array(Math.min(chosen?.counts.episodes ?? 3, 6)) as _, i (i)}<span class="ghost"></span>{/each}
        </div>
      {/if}
    </section>
  {/if}

  {#if crew.length}
    <div class="rows">
      <Row title="Cast and crew" id="row-people">
        {#each crew as c, i (i)}<li><PersonCard credit={c} /></li>{/each}
      </Row>
    </div>
  {/if}
</div>

{#if menu}
  <Menu {...menu} onclose={() => (menu = null)} />
{/if}
<Confirm bind:ask={question} />
<FileDetails bind:open bind:version {files} />

<style>
  .over {
    position: relative;
    padding-top: 276px;
  }
  .episodes {
    display: flex;
    flex-direction: column;
    gap: 20px;
    margin-top: 56px;
  }
  .seasons {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-4);
    max-width: 1280px;
  }
  .one {
    margin: 0;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin: 0 0 0 -8px;
    padding: 0;
    list-style: none;
    max-width: 1296px;
  }
  .wait {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .ghost {
    display: block;
    width: 240px;
    aspect-ratio: 16 / 9;
    margin: 8px 0;
    border-radius: var(--radius-s);
    background: var(--surface-2);
  }
  .rows {
    margin-top: 56px;
  }
  .vh {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  @media (max-width: 599px) {
    .over {
      padding-top: calc(min(540px, 56vw) - 48px);
    }
    .seasons {
      flex-direction: column;
      align-items: flex-start;
    }
    .ghost {
      width: 128px;
    }
  }
</style>
