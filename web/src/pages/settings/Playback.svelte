<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Playback: what the player does by itself. Kept in this browser, for the
     person choosing. -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import Switch from '../../components/Switch.svelte'
  import { load, save, type Settings } from '../../lib/player/appearance.ts'
  import { session } from '../../lib/session.svelte.ts'

  const who = session.current?.id ?? 0
  let settings = $state<Settings>(load(who))
</script>

<Block title="Episodes" note="Kept in this browser, for you.">
  <Switch
    label="Play the next episode"
    bind:on={
      () => settings.next,
      (v) => {
        settings = { ...settings, next: v }
        save(who, settings)
      }
    }>It starts by itself when one ends</Switch
  >
</Block>
