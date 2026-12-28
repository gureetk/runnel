<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Matching a series: the series chosen, how its files are numbered, the
     offsets, and a preview of how the files map before anything is saved
     (docs/04-api.md, section 8.4; docs/06-library-and-metadata.md,
     sections 6.5 and 6.7). -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import ChoiceChips from '../../components/ChoiceChips.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import TextField from '../../components/TextField.svelte'
  import { api, ApiError, type Candidate, type MatchChoice, type MatchPreview, type ReviewItem } from '../../lib/api.ts'
  import { tick, untrack } from 'svelte'
  import { mapped, offset, offsetLimits, sample, showNumbering } from '../../lib/reviewadmin.ts'

  let {
    open = $bindable(false),
    item,
    candidate,
    token,
    onmatched,
  }: {
    open?: boolean
    item: ReviewItem
    candidate: Pick<Candidate, 'id' | 'title' | 'year' | 'poster'>
    token: string
    onmatched: (label: string) => void
  } = $props()

  type Numbering = NonNullable<MatchChoice['numbering']>
  const id = $props.id()
  const numberingId = `${id}-numbering`
  let numbering = $state<Numbering>('')
  let seasonOffset = $state('')
  let episodeOffset = $state('')
  let preview = $state<MatchPreview | null>(null)
  let loading = $state(false)
  let previewEl = $state<HTMLElement>()
  let previewMinH = $state(0)
  let problem = $state('')
  let busy = $state(false)
  let numberingOpen = $state(false)
  let unmappedWarning = $state(false)

  const numberings = [
    { value: '', label: 'As the names say', help: 'Runnel works it out from the file names.' },
    { value: 'seasons', label: 'By season', help: 'Episode numbers start again each season.' },
    { value: 'absolute', label: 'One running count', help: 'Episode numbers never start again, such as 1 to 300.' },
  ] as const
  const so = $derived(offset(seasonOffset, offsetLimits.season))
  const eo = $derived(offset(episodeOffset, offsetLimits.episode))
  const valid = $derived(!Number.isNaN(so) && !Number.isNaN(eo))
  const choice = $derived<MatchChoice>({ provider: 'tmdb', value: candidate.id, numbering, season_offset: so, episode_offset: eo })
  const showOptions = $derived(showNumbering(numberingOpen, preview))

  function say(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.code === 'no_key') return 'There is no metadata key: matching needs one.'
      if (e.code === 'upstream') return 'TMDB cannot be asked right now. Try again.'
      if (e.status === 400) return 'TMDB has no series with that id.'
      if (e.status === 404) return 'This item is not there any more.'
      if (e.status === 0) return "Can't reach the server. Try again."
      return e.message
    }
    return String(e)
  }

  function keepPreviewHeight() {
    if (previewEl) previewMinH = Math.max(previewMinH, previewEl.offsetHeight)
  }

  // The preview follows the choices, a moment after the last change.
  $effect(() => {
    const c = choice
    if (!open) return
    if (!valid) {
      loading = false
      return
    }
    untrack(keepPreviewHeight)
    loading = true
    problem = ''
    const timer = setTimeout(() => {
      api
        .previewMatch(token, item.id, c)
        .then(async (p) => {
          if (c !== choice) return
          preview = p
          loading = false
          unmappedWarning = p.unmapped > 0
          if (showNumbering(numberingOpen, p)) numberingOpen = true
          await tick()
          keepPreviewHeight()
        })
        .catch((e) => {
          if (c !== choice) return
          preview = null
          loading = false
          problem = say(e)
        })
    }, 300)
    return () => clearTimeout(timer)
  })

  function closed() {
    numbering = ''
    seasonOffset = ''
    episodeOffset = ''
    numberingOpen = false
    unmappedWarning = false
    preview = null
    loading = false
    previewMinH = 0
    problem = ''
  }

  async function match() {
    if (busy || !valid) return
    busy = true
    try {
      await api.match(token, item.id, choice)
      open = false
      onmatched(`${item.title} matched to ${candidate.title || `TMDB ${candidate.id}`}`)
    } catch (e) {
      problem = say(e)
    } finally {
      busy = false
    }
  }
</script>

<Dialog bind:open title="Match {item.title}" width={600} onclose={closed}>
  <div class="chosen">
    {#if candidate.poster}<img src={candidate.poster} alt="" width="60" height="90" />{:else}<span class="poster"></span>{/if}
    <span class="two">
      <span class="t-title-s">{candidate.title || 'A series at TMDB'}</span>
      <span class="t-body-m ink2 tnum">{candidate.year ?? 'No year'} · TMDB {candidate.id}</span>
      {#if preview}<span class="t-body-m ink2" class:dimmed={loading}>{mapped(preview)}</span>{/if}
    </span>
    <Button variant="text" onclick={() => (open = false)}>Change</Button>
  </div>
  <div
    class="preview"
    bind:this={previewEl}
    style:min-height={previewMinH ? `${previewMinH}px` : undefined}
    aria-live="polite"
    aria-busy={loading}
  >
    {#if problem}
      <p class="t-body-m error">{problem}</p>
    {:else if preview}
      <ul class="t-body-m tnum" class:dimmed={loading}>
        <!-- Keyed by place: two files can carry the same number. -->
        {#each preview.samples as s, i (i)}<li>{sample(s)}</li>{/each}
      </ul>
    {:else}
      <p class="t-body-m ink2">Working out how the files map…</p>
    {/if}
  </div>
  <div class="toggle">
    <Button variant="text" expanded={showOptions} controls={showOptions ? numberingId : undefined} onclick={() => (numberingOpen = true)}>
      Change numbering
    </Button>
  </div>
  {#if showOptions}
    <div class="options" id={numberingId}>
      {#if unmappedWarning}
        <p class="t-body-m warn">Some files don't line up with TMDB's episodes. Choose how your files are numbered.</p>
      {/if}
      <div class="numbering">
        <span class="t-label-l" aria-hidden="true">How its files are numbered</span>
        <ChoiceChips label="How its files are numbered" options={numberings} bind:value={numbering} />
        <dl class="hints t-body-m ink2">
          {#each numberings as o (o.value)}
            <div>
              <dt class:selected={numbering === o.value}>{o.label}</dt>
              <dd>{o.help}</dd>
            </div>
          {/each}
        </dl>
      </div>
      <div class="offset-group">
        <div class="offsets">
          <TextField label="Season offset" bind:value={seasonOffset} width="160px" error={Number.isNaN(so) ? 'A whole number, -100 to 100.' : ''} />
          <TextField label="Episode offset" bind:value={episodeOffset} width="160px" error={Number.isNaN(eo) ? 'A whole number, -10,000 to 10,000.' : ''} />
        </div>
        <p class="t-body-m ink2">Added to every file's season or episode number. Can be left empty.</p>
      </div>
    </div>
  {/if}
  <p class="t-body-m ink2">A match is kept by folder: rescans never undo it, and nothing overwrites it.</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Cancel</Button>
    <Button variant="primary" {busy} disabled={!valid} onclick={match}>Match</Button>
  {/snippet}
</Dialog>

<style>
  .chosen {
    display: flex;
    flex: none;
    align-items: center;
    gap: var(--space-4);
    padding: var(--space-3);
    border-radius: var(--radius-s);
    background: var(--surface-2);
  }
  img,
  .poster {
    width: 60px;
    height: 90px;
    border-radius: var(--radius-xs, 4px);
    background: var(--surface-3);
    object-fit: cover;
    flex: none;
  }
  .two {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .toggle {
    display: flex;
    flex: none;
    align-items: flex-start;
    margin: calc(var(--space-2) * -1) 0;
  }
  .toggle :global(.btn) {
    margin-left: 2px;
  }
  .options {
    display: flex;
    flex: none;
    flex-direction: column;
    gap: var(--space-4);
    padding: var(--space-4);
    border-radius: var(--radius-s);
    background: var(--surface-2);
  }
  .numbering {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .hints {
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .hints > div {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-2);
  }
  .hints dt {
    font-weight: 500;
  }
  .hints dt::after {
    content: ':';
  }
  .hints dt.selected {
    color: var(--ink);
  }
  .hints dd {
    margin: 0;
  }
  .offset-group {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .offsets {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
  }
  .preview {
    flex: none;
    padding: var(--space-3) var(--space-4);
    border-radius: var(--radius-s);
    background: var(--surface-2);
    min-height: 48px;
  }
  .dimmed {
    opacity: 0.5;
    transition: opacity var(--dur-short);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
  }
  .ink2 {
    color: var(--ink-2);
  }
  .warn {
    color: var(--warn);
  }
  .error {
    color: var(--error);
  }
</style>
