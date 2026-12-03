<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- What a library holds: four kinds as chips, a line on what the chosen one
     means, and for shows and mixed libraries the switch to match as anime
     (docs/18-web-interface.md, section 5). Editing a library (from), only
     its own kind and, for films or shows, Mixed can be chosen (D49). -->
<script lang="ts">
  import ChoiceChips from './ChoiceChips.svelte'
  import Switch from './Switch.svelte'
  import type { Library } from '../lib/api.ts'

  type Kind = Library['kind']

  let {
    kind = $bindable(),
    anime = $bindable(false),
    animeFiles,
    from,
    onchange,
  }: { kind: Kind; anime?: boolean; animeFiles: boolean; from?: Kind; onchange?: (kind: Kind, before: Kind) => void } = $props()

  const allowed = (k: Kind) => !from || k === from || (k === 'mixed' && (from === 'movies' || from === 'shows'))
  const kinds = $derived(
    (
      [
        { value: 'movies', label: 'Films' },
        { value: 'shows', label: 'Shows' },
        { value: 'mixed', label: 'Mixed' },
        { value: 'videos', label: 'Home videos' },
      ] as const
    ).map((k) => ({ ...k, disabled: !allowed(k.value) })),
  )

  const lines: Record<Kind, string> = {
    movies: 'Each film is a folder of its own, or a file.',
    shows: 'Each folder is a series, with its seasons.',
    mixed: 'Each folder is read as a film or a series.',
    videos: 'Every video is its own item. Nothing is looked up.',
  }

  const matched = $derived(kind === 'shows' || kind === 'mixed')
</script>

<div class="kind">
  <span class="t-label-l" aria-hidden="true">What it holds</span>
  <ChoiceChips label="What it holds" options={kinds} bind:value={kind} {onchange} />
  <p class="t-body-m ink2">
    {from && kind !== from ? 'Saved, its folders are read again, each as a film or a series. It cannot be undone.' : lines[kind]}
  </p>
  {#if matched}
    <Switch label="Match as anime" bind:on={anime}>
      {animeFiles
        ? 'Each folder is matched through the anime lists first, then by TMDB.'
        : 'The anime lists are off: until an admin turns them on in About, each folder is matched by TMDB alone.'}
    </Switch>
  {/if}
</div>

<style>
  .kind {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .kind > p {
    padding: 0 var(--space-1);
  }
  .kind :global(.row) {
    margin-top: var(--space-1);
    max-width: 520px;
  }
</style>
