<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- What a library holds: four kinds as chips, a line on what the chosen one
     means, and for every kind but home videos the switch to match as anime
     (docs/18-web-interface.md, section 5). Editing a library (from), only
     its own kind and, for films or shows, Mixed can be chosen (D49). -->
<script lang="ts">
  import { tick } from 'svelte'
  import AnimeFileList from './AnimeFileList.svelte'
  import Button from './Button.svelte'
  import ChoiceChips from './ChoiceChips.svelte'
  import Icon from './Icon.svelte'
  import Switch from './Switch.svelte'
  import { api, ApiError, type Library, type Settings } from '../lib/api.ts'
  import { animeLine, canBeAnime } from '../lib/libraryadmin.ts'
  import { warning } from '../lib/icons.ts'

  type Kind = Library['kind']

  let {
    kind = $bindable(),
    anime = $bindable(false),
    animeSettings,
    token = '',
    from,
    onchange,
    onanimechanged,
  }: {
    kind: Kind
    anime?: boolean
    animeSettings?: Settings['anime_files'] | null
    token?: string
    from?: Kind
    onchange?: (kind: Kind, before: Kind) => void
    onanimechanged?: (settings: Settings) => void
  } = $props()

  let downloading = $state(false)
  let downloaded = $state(false)
  let downloadError = $state('')
  let doneEl = $state<HTMLElement>()

  const animeFiles = $derived(!!animeSettings?.enabled)
  const files = $derived(animeSettings?.files ?? [])
  const noticeShown = $derived(anime && !!animeSettings && !animeSettings.enabled)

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

  async function downloadAnime() {
    if (downloading || !token || !files.length) return
    downloading = true
    downloadError = ''
    try {
      const updated = await api.changeSettings(token, { anime_files: true })
      downloaded = true
      onanimechanged?.(updated)
      await tick()
      doneEl?.focus()
    } catch (e) {
      downloadError =
        e instanceof ApiError && e.status === 0
          ? "Can't reach the server. You can still save the library, or try again."
          : e instanceof ApiError
            ? `${e.message} You can still save the library, or try again.`
            : 'The anime files could not be started. You can still save the library, or try again.'
    } finally {
      downloading = false
    }
  }
</script>

<div class="kind">
  <span class="t-label-l" aria-hidden="true">What it holds</span>
  <ChoiceChips label="What it holds" options={kinds} bind:value={kind} {onchange} />
  <p class="t-body-m ink2">
    {from && kind !== from ? 'Saved, its folders are read again, each as a film or a series. It cannot be undone.' : lines[kind]}
  </p>
  {#if canBeAnime(kind)}
    <Switch label="Match as anime" bind:on={anime}>{animeLine(kind, animeFiles, noticeShown)}</Switch>
    {#if noticeShown && animeSettings}
      <div class="anime-notice" role="status">
        <div class="notice-head">
          <Icon shape={warning} size={20} />
          <span class="t-title-s">Anime matching is not fully on yet</span>
        </div>
        <p class="t-body-m">
          Romanised titles go to review until the server downloads these two lists. Nothing is downloaded until you agree here.
        </p>
        {#if files.length}
          <div class="files"><AnimeFileList {files} compact /></div>
        {:else}
          <p class="t-body-m ink2">The server did not list the anime files. Turn them on in Server › About.</p>
        {/if}
        {#if downloadError}
          <p class="t-body-m error" role="alert">{downloadError}</p>
        {/if}
        <div class="notice-actions">
          <Button variant="tonal" busy={downloading} disabled={!token || !files.length} onclick={downloadAnime}>
            {downloading ? 'Starting download…' : 'Download the anime files'}
          </Button>
          <span class="t-body-m ink2">You can leave this off and still save the library as anime.</span>
        </div>
      </div>
    {:else if anime && downloaded}
      <div class="anime-notice done" role="status" tabindex="-1" bind:this={doneEl}>
        <p class="t-body-m">The anime files are being downloaded.</p>
      </div>
    {/if}
  {/if}
</div>

<style>
  .kind {
    display: flex;
    flex: none;
    flex-direction: column;
    gap: var(--space-2);
  }
  .kind > p {
    padding: 0 var(--space-1);
    margin: 0;
  }
  .kind :global(.row) {
    margin-top: var(--space-1);
    max-width: 520px;
  }
  .anime-notice {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    padding: var(--space-4);
    border-radius: var(--radius-s);
    border: var(--hairline) solid var(--outline-2);
    border-left: 4px solid var(--warn);
    background: var(--surface-2);
    color: var(--ink);
    max-width: 520px;
    overflow-wrap: anywhere;
  }
  .anime-notice.done {
    border-color: transparent;
    border-left-color: var(--primary);
    background: var(--primary-c);
    color: var(--on-primary-c);
    padding: var(--space-3) var(--space-4);
    outline: none;
  }
  .notice-head {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    color: var(--warn);
  }
  .notice-head :global(svg) {
    flex: none;
  }
  .anime-notice p {
    margin: 0;
  }
  .files {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .notice-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
  }
  .ink2 {
    color: var(--ink-2);
  }
  .error {
    color: var(--error);
    overflow-wrap: anywhere;
  }
</style>
