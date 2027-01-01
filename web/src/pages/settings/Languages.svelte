<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Languages: the person's audio and subtitle defaults, for everything and
     for each library, and the series and seasons that have a choice of their
     own, each with Reset (docs/04-api.md, section 7.8; D110). A change is
     saved at once. -->
<script lang="ts">
  import { tick } from 'svelte'
  import Block from '../../components/Block.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Button from '../../components/Button.svelte'
  import Banner from '../../components/Banner.svelte'
  import ChoiceRows from './ChoiceRows.svelte'
  import { api, type Library, type MyPrefs, type Prefs, type SeasonPrefs } from '../../lib/api.ts'
  import { libraries } from '../../lib/libraries.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { bySeries, choiceLine, choiceOf, seasonName, withChange, type SeriesChoices } from '../../lib/settings.ts'

  const token = $derived(session.current?.token ?? '')
  let mine = $state.raw<MyPrefs | null>(null)
  let failed = $state(false)
  // The library whose rows are open.
  let changing = $state<number | null>(null)
  const id = $props.id()
  // How often the page asked, how often something was changed, and the last
  // change on its way: an answer from before a change is not shown over it.
  let asked = 0
  let changed = 0
  let saving: Promise<unknown> = Promise.resolve()

  const ownOf = (l: Library) => mine?.libraries.find((p) => p.library_id === l.id)
  const choices = $derived(mine ? bySeries(mine.series, mine.seasons) : [])

  function load() {
    if (!token) return
    const by = token
    const turn = ++asked
    failed = false
    let at = 0
    saving
      .catch(() => {})
      .then(() => {
        at = changed
        return api.prefs(by)
      })
      .then((r) => {
        if (turn !== asked) return
        if (at === changed) mine = r
        else load()
      })
      .catch(() => {
        if (turn === asked) failed = true
      })
  }
  $effect(load)

  // save shows a change at once, and takes it back when it cannot be saved.
  async function save(next: MyPrefs, send: () => Promise<void>, sorry: string): Promise<boolean> {
    const before = mine
    mine = next
    changed++
    saving = send()
    try {
      await saving
      return true
    } catch {
      if (mine === next) mine = before
      else load()
      snack.show(sorry)
      return false
    }
  }

  function change(p: Partial<Prefs>) {
    if (!mine) return
    const defaults = withChange(mine.defaults, p)
    save({ ...mine, defaults }, () => api.setPrefs(token, defaults), 'Your languages could not be saved. Try again.')
  }

  // A library's first change starts from the choice for everything, so that
  // its rows say all of what it is.
  function changeLibrary(l: Library, p: Partial<Prefs>) {
    if (!mine) return
    const choice = withChange(ownOf(l) ?? mine.defaults, p)
    const others = mine.libraries.filter((x) => x.library_id !== l.id)
    save({ ...mine, libraries: [...others, { library_id: l.id, name: l.name, ...choice }] }, () => api.setLibraryPrefs(token, l.id, choice), `${l.name}'s languages could not be saved. Try again.`)
  }

  // reset forgets choices and offers them back. The reset and its Undo are
  // this person's, whoever is at the browser by the time they run.
  async function reset(next: MyPrefs, name: string, said: string, forget: (by: string) => Promise<void>, restore: (by: string) => Promise<void>) {
    const by = token
    const who = session.current?.id
    if (!(await save(next, () => forget(by), `${name} could not be reset. Try again.`)) || session.current?.id !== who) return
    snack.show(said, {
      label: 'Undo',
      run: () => {
        restore(by)
          .catch(() => snack.show(`${name}'s choice could not be put back.`))
          .finally(load)
      },
    })
  }

  // The library's Reset goes with its choice, so the focus moves to the
  // button that stays in its row.
  async function resetLibrary(l: Library) {
    const own = ownOf(l)
    if (!mine || !own) return
    const choice = choiceOf(own)
    reset(
      { ...mine, libraries: mine.libraries.filter((x) => x !== own) },
      l.name,
      `${l.name} follows your languages for everything again`,
      (by) => api.resetLibraryPrefs(by, l.id),
      (by) => api.setLibraryPrefs(by, l.id, choice),
    )
    await tick()
    document.querySelector<HTMLElement>(`[id="${id}-row-${l.id}"] button`)?.focus()
  }

  // A series' reset forgets its seasons' choices too, and Undo puts back the
  // series' first, since that forgets them as well.
  function resetSeries(s: SeriesChoices) {
    if (!mine) return
    reset(
      { ...mine, series: mine.series.filter((x) => x.series_id !== s.id), seasons: mine.seasons.filter((x) => x.series_id !== s.id) },
      s.title,
      `${s.title} follows your languages again`,
      (by) => api.resetItemPrefs(by, s.id),
      async (by) => {
        if (s.own) await api.setItemPrefs(by, s.id, choiceOf(s.own))
        for (const x of s.seasons) await api.putSeasonPrefs(by, x.season_id, choiceOf(x))
      },
    )
  }

  const seasonTitle = (s: SeasonPrefs) => `${s.series_title} · ${seasonName(s)}`
  function resetSeason(s: SeasonPrefs) {
    if (!mine) return
    reset(
      { ...mine, seasons: mine.seasons.filter((x) => x.season_id !== s.season_id) },
      seasonTitle(s),
      `${seasonTitle(s)}: the series' choice again`,
      (by) => api.resetItemPrefs(by, s.season_id),
      (by) => api.putSeasonPrefs(by, s.season_id, choiceOf(s)),
    )
  }
</script>

{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>Your languages could not be loaded.</Banner></div>
{:else if mine}
  <Block title="For everything you watch" note="A library's choice wins over these, and a choice made while watching a series wins over both.">
    <ChoiceRows value={mine.defaults} onchange={change} />
  </Block>

  {#if libraries.list.length}
    <Block title="For one library" note="A library's choice starts as a copy of the one for everything.">
      {#each libraries.list as l (l.id)}
        {@const own = ownOf(l)}
        {@const open = changing === l.id}
        <div id="{id}-row-{l.id}">
          <SettingRow label={l.name} line={own ? choiceLine(own) : 'As for everything'}>
            {#snippet trail()}
              {#if own}<Button variant="text" onclick={() => resetLibrary(l)}>Reset<span class="visually-hidden">{` ${l.name}`}</span></Button>{/if}
              <Button variant="text" expanded={open} controls={open ? `${id}-${l.id}` : undefined} onclick={() => (changing = open ? null : l.id)}>
                {open ? 'Done' : 'Change'}<span class="visually-hidden">{` ${l.name}`}</span>
              </Button>
            {/snippet}
          </SettingRow>
        </div>
        {#if open}
          <div class="inner" role="group" aria-label={l.name} id="{id}-{l.id}">
            <ChoiceRows value={own ?? mine.defaults} behind={mine.defaults} onchange={(p) => changeLibrary(l, p)} />
          </div>
        {/if}
      {/each}
    </Block>
  {/if}

  <Block
    title="Series and seasons with their own choice"
    note={choices.length
      ? "A season without a choice of its own follows its series. Reset on a series forgets its seasons' choices too."
      : 'None yet. A choice of tracks made while watching is kept for the season and its series, and shows here.'}
  >
    {#each choices as s (s.id)}
      {#if s.own}
        <SettingRow label={s.title} line={choiceLine(s.own)}>
          {#snippet trail()}<Button variant="text" onclick={() => resetSeries(s)}>Reset<span class="visually-hidden">{` ${s.title}`}</span></Button>{/snippet}
        </SettingRow>
      {/if}
      {#each s.seasons as x (x.season_id)}
        <SettingRow label={seasonTitle(x)} line={choiceLine(x)}>
          {#snippet trail()}<Button variant="text" onclick={() => resetSeason(x)}>Reset<span class="visually-hidden">{` ${seasonTitle(x)}`}</span></Button>{/snippet}
        </SettingRow>
      {/each}
    {:else}
      <SettingRow label="No series has a choice of its own" />
    {/each}
  </Block>
{/if}

<style>
  .banner {
    margin-bottom: var(--space-6);
  }
  .inner {
    margin: 0 var(--space-4) var(--space-2);
    border-radius: var(--radius-s);
    background: var(--surface-2);
  }
</style>
