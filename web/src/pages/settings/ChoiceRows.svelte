<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The three rows of a choice of languages: the audio, whether subtitles
     are shown, and theirs. For a library's default, behind is the choice for
     everything, which says what this one leaves open (docs/10-clients.md,
     section 3, rule 5). -->
<script lang="ts">
  import MenuRow from '../../components/MenuRow.svelte'
  import type { Prefs } from '../../lib/api.ts'
  import { languageName, languageOptions, subLine, subModes, type SubMode } from '../../lib/settings.ts'

  let { value, behind, onchange }: { value: Prefs; behind?: Prefs; onchange: (p: Partial<Prefs>) => void } = $props()

  const asBehind = 'As for everything'
  const noAudio = $derived(behind ? asBehind : languageName(null))
  // Forced only needs no language: it takes that of the audio.
  const noSubs = $derived(!behind ? languageName(null) : value.sub_mode === 'forced' ? "The audio's language" : asBehind)
  const open = $derived(!!behind && !value.sub_lang && (value.sub_mode === 'on' || value.sub_mode === 'auto'))
</script>

<MenuRow
  label="Audio language"
  line="When a file has it"
  options={languageOptions(value.audio_lang, noAudio)}
  value={value.audio_lang ?? ''}
  text={value.audio_lang ? languageName(value.audio_lang) : noAudio}
  onchange={(v) => onchange({ audio_lang: v || null })}
/>
<MenuRow
  label="Show subtitles"
  line={open ? 'As for everything, until a subtitle language is chosen' : subLine(value.sub_mode, value.audio_lang ?? behind?.audio_lang ?? null)}
  options={subModes}
  value={value.sub_mode}
  text={subModes.find((m) => m.value === value.sub_mode)?.label ?? ''}
  quiet
  onchange={(v: SubMode) => onchange({ sub_mode: v })}
/>
<MenuRow
  label="Subtitle language"
  options={languageOptions(value.sub_lang, noSubs)}
  value={value.sub_lang ?? ''}
  text={value.sub_lang ? languageName(value.sub_lang) : noSubs}
  onchange={(v) => onchange({ sub_lang: v || null })}
/>
