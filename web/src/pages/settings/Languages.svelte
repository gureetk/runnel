<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Languages: the person's audio and subtitle defaults, and the series that
     have a choice of their own, each with Reset (docs/04-api.md, section
     7.8). A change is saved at once. -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import MenuRow from '../../components/MenuRow.svelte'
  import SettingRow from '../../components/SettingRow.svelte'
  import Button from '../../components/Button.svelte'
  import Banner from '../../components/Banner.svelte'
  import { api, type Prefs, type SeriesPrefs } from '../../lib/api.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'
  import { choiceOf, languageName, languageOptions, seriesLine, subLine, subModes, withChange, type SubMode } from '../../lib/settings.ts'

  const token = $derived(session.current?.token ?? '')
  let defaults = $state<Prefs | null>(null)
  let series = $state<SeriesPrefs[]>([])
  let failed = $state(false)

  function load() {
    if (!token) return
    failed = false
    api
      .prefs(token)
      .then((r) => {
        defaults = r.defaults
        series = r.series
      })
      .catch(() => (failed = true))
  }
  $effect(load)

  async function change(p: Partial<Prefs>) {
    if (!defaults) return
    const before = defaults
    defaults = withChange(defaults, p)
    try {
      await api.setPrefs(token, defaults)
    } catch {
      defaults = before
      snack.show('Your languages could not be saved. Try again.')
    }
  }

  async function reset(s: SeriesPrefs) {
    // The reset and its Undo are this person's, whoever is at the browser
    // by the time they run.
    const by = token
    const who = session.current?.id
    series = series.filter((x) => x.series_id !== s.series_id)
    try {
      await api.resetSeriesPrefs(by, s.series_id)
    } catch {
      series = [...series, s].sort((a, b) => a.title.localeCompare(b.title))
      snack.show(`${s.title} could not be reset. Try again.`)
      return
    }
    if (session.current?.id !== who) return
    snack.show(`${s.title} follows your languages again`, {
      label: 'Undo',
      run: () => {
        api
          .setSeriesPrefs(by, s.series_id, choiceOf(s))
          .then(() => (series = [...series, s].sort((a, b) => a.title.localeCompare(b.title))))
          .catch(() => snack.show(`${s.title}'s choice could not be put back.`))
      },
    })
  }
</script>

{#if failed}
  <div class="banner"><Banner action="Try again" onaction={load}>Your languages could not be loaded.</Banner></div>
{:else if defaults}
  <Block title="For everything you watch" note="A choice made while watching a series is kept for that series and wins over these.">
    <MenuRow
      label="Audio language"
      line="When a file has it"
      options={languageOptions(defaults.audio_lang)}
      value={defaults.audio_lang ?? ''}
      text={languageName(defaults.audio_lang)}
      onchange={(v) => change({ audio_lang: v || null })}
    />
    <MenuRow
      label="Show subtitles"
      line={subLine(defaults.sub_mode, defaults.audio_lang)}
      options={subModes}
      value={defaults.sub_mode}
      text={subModes.find((m) => m.value === defaults?.sub_mode)?.label ?? ''}
      quiet
      onchange={(v: SubMode) => change({ sub_mode: v })}
    />
    <MenuRow
      label="Subtitle language"
      options={languageOptions(defaults.sub_lang)}
      value={defaults.sub_lang ?? ''}
      text={languageName(defaults.sub_lang)}
      onchange={(v) => change({ sub_lang: v || null })}
    />
  </Block>

  <Block title="Series with their own choice" note={series.length ? undefined : 'None yet. A choice of tracks made while watching a series is kept for that series, and shows here.'}>
    {#each series as s (s.series_id)}
      <SettingRow label={s.title} line={seriesLine(s)}>
        {#snippet trail()}<Button variant="text" onclick={() => reset(s)}>Reset</Button>{/snippet}
      </SettingRow>
    {:else}
      <SettingRow label="No series has a choice of its own" />
    {/each}
  </Block>
{/if}

<style>
  .banner {
    margin-bottom: var(--space-6);
  }
</style>
