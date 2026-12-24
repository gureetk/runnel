<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Subtitle appearance: size, place and the box behind plain subtitles, with
     a preview. Kept in this browser, for the person choosing (DS7). -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import ChoiceChips from '../../components/ChoiceChips.svelte'
  import CueLines from '../../components/CueLines.svelte'
  import Switch from '../../components/Switch.svelte'
  import { lifts, load, save, sizes, type Settings } from '../../lib/player/appearance.ts'
  import { session } from '../../lib/session.svelte.ts'

  const who = session.current?.id ?? 0
  let settings = $state<Settings>(load(who))

  const sizeNames: { value: Settings['size']; label: string }[] = [
    { value: 'smaller', label: 'Smaller' },
    { value: 'default', label: 'Default' },
    { value: 'larger', label: 'Larger' },
    { value: 'largest', label: 'Largest' },
  ]
  const places: { value: Settings['position']; label: string }[] = [
    { value: 'bottom', label: 'Bottom' },
    { value: 'higher', label: 'A little higher' },
    { value: 'highest', label: 'Higher' },
  ]

  function change(next: Partial<Settings>) {
    settings = { ...settings, ...next }
    save(who, settings)
  }

  const sample = [[{ text: 'We should be back before the tide turns.', italic: false }]]
</script>

<div class="preview" role="img" aria-label="How subtitles look with these choices">
  <div class="place" style:bottom="{(0.05 + lifts[settings.position]) * 100}%" style:font-size="calc(max(14px, 4.2cqh) * {sizes[settings.size]})">
    <CueLines lines={sample} box={settings.box} />
  </div>
</div>

<Block title="Size">
  <div class="pick">
    <ChoiceChips label="Size" options={sizeNames} value={settings.size} onchange={(v) => change({ size: v })} />
  </div>
</Block>

<Block title="Position">
  <div class="pick">
    <ChoiceChips label="Position" options={places} value={settings.position} onchange={(v) => change({ position: v })} />
  </div>
</Block>

<Block title="Background" note="Size and position apply to every subtitle. The box is only behind plain ones: styled subtitles keep their own look. Kept in this browser, for you.">
  <Switch label="Background box" bind:on={() => settings.box, (v) => change({ box: v })}>A dark box behind the words</Switch>
</Block>

<style>
  .preview {
    position: relative;
    width: 100%;
    max-width: 720px;
    aspect-ratio: 16 / 9;
    margin-bottom: 28px;
    overflow: hidden;
    border-radius: var(--radius-m);
    background: linear-gradient(180deg, #3b5566 0%, #8a8f86 55%, #2b2a27 100%);
    container-type: size;
  }
  .place {
    position: absolute;
    left: 0;
    right: 0;
  }
  .pick {
    padding: var(--space-3);
  }
</style>
