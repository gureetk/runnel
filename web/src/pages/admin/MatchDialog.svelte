<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Matching a film or a series: the title chosen, and for a series how its
     files are numbered, the offsets, and a preview of how the files map,
     before anything is saved (docs/04-api.md, section 8.4;
     docs/06-library-and-metadata.md, sections 6.5 and 6.7). For an item
     that is matched it begins from that match; with find, another title is
     found in the dialog itself. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import ChoiceChips from '../../components/ChoiceChips.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import TextField from '../../components/TextField.svelte'
  import FindMatch from './FindMatch.svelte'
  import { api, ApiError, img, type MatchChoice, type MatchNow, type MatchPreview, type ReviewItem } from '../../lib/api.ts'
  import { tick, untrack } from 'svelte'
  import {
    choiceOf,
    mapped,
    matchProblem,
    numbered,
    offset,
    offsetLimits,
    sample,
    showNumbering,
    type Choice,
  } from '../../lib/reviewadmin.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let {
    open = $bindable(false),
    item,
    choice: given,
    current = null,
    find = false,
    token,
    onmatched,
  }: {
    open?: boolean
    item: Pick<ReviewItem, 'id' | 'type' | 'title'>
    choice: Choice | null
    // The match the item has, where it has one.
    current?: MatchNow | null
    find?: boolean
    token: string
    onmatched: (label: string) => void
  } = $props()

  type Numbering = NonNullable<MatchChoice['numbering']>
  const id = $props.id()
  const numberingId = `${id}-numbering`
  let picked = $state<Choice | null>(null)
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
  let chosenEl = $state<HTMLElement>()

  const series = $derived(item.type === 'series')
  const was = $derived(current ? choiceOf(current) : null)
  // Whether the title chosen is the one the item is matched to.
  const same = $derived(!!was && picked?.id === was.id)

  // begin takes a title: the one the item has, with the numbering and the
  // offsets kept with it, and any other with none.
  function begin(c: Choice | null) {
    const kept = current && c && was?.id === c.id ? current : null
    picked = c
    numbering = kept?.numbering ?? ''
    seasonOffset = kept?.season_offset ? String(kept.season_offset) : ''
    episodeOffset = kept?.episode_offset ? String(kept.episode_offset) : ''
    numberingOpen = !!(numbering || seasonOffset || episodeOffset)
    unmappedWarning = false
    preview = null
    loading = false
    previewMinH = 0
    problem = ''
  }
  $effect.pre(() => {
    if (open) untrack(() => begin(given))
  })

  async function pick(c: Choice) {
    begin(c)
    await tick()
    // The button that chose it is gone: the focus goes to what was chosen,
    // which takes it at no other time.
    if (chosenEl) chosenEl.tabIndex = -1
    chosenEl?.focus()
  }

  function change() {
    if (find) begin(null)
    else open = false
  }

  const numberings = [
    { value: '', label: 'As the names say', help: 'Runnel works it out from the file names.' },
    { value: 'seasons', label: 'By season', help: 'Episode numbers start again each season.' },
    { value: 'absolute', label: 'One running count', help: 'Episode numbers never start again, such as 1 to 300.' },
  ] as const
  const so = $derived(offset(seasonOffset, offsetLimits.season))
  const eo = $derived(offset(episodeOffset, offsetLimits.episode))
  const valid = $derived(!Number.isNaN(so) && !Number.isNaN(eo))
  const choice = $derived<MatchChoice>(
    series
      ? { provider: 'tmdb', value: picked?.id ?? '', numbering, season_offset: so, episode_offset: eo }
      : { provider: 'tmdb', value: picked?.id ?? '' },
  )
  // Whether what would be saved is a match that Runnel made, as it is.
  const untouched = $derived(
    same && current?.match.state === 'matched' && numbering === (current.numbering ?? '') && so === current.season_offset && eo === current.episode_offset,
  )
  const showOptions = $derived(showNumbering(numberingOpen, preview))

  const say = (e: unknown) => (e instanceof ApiError && e.status === 400 ? `TMDB has no ${series ? 'series' : 'film'} with that id.` : matchProblem(e))

  function keepPreviewHeight() {
    if (previewEl) previewMinH = Math.max(previewMinH, previewEl.offsetHeight)
  }

  // The preview follows the choices, a moment after the last change.
  $effect(() => {
    const c = choice
    if (!open || !series || !c.value) return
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

  async function match() {
    if (busy || !valid || !picked) return
    busy = true
    try {
      const to = picked
      const r = await api.match(token, item.id, choice)
      open = false
      if (r?.changed === false) snack.show('Nothing was changed')
      else if (same && was) onmatched(series ? `${item.title} is numbered as chosen` : `${item.title} stays as it is matched`)
      else onmatched(`${item.title} matched to ${to.title || `TMDB ${to.id}`}`)
    } catch (e) {
      problem = say(e)
    } finally {
      busy = false
    }
  }
</script>

<Dialog bind:open title={was ? `Change the match of ${item.title}` : `Match ${item.title}`} width={600}>
  {#if picked}
    <div class="chosen">
      {#if typeof picked.poster === 'string'}<img src={picked.poster} alt="" width="60" height="90" />
      {:else if picked.poster}<img src={img(picked.poster, 120)} alt="" width="60" height="90" />
      {:else}<span class="poster"></span>{/if}
      <span class="two" bind:this={chosenEl}>
        <span class="t-title-s">{picked.title || (series ? 'A series at TMDB' : 'A film at TMDB')}</span>
        <span class="t-body-m ink2 tnum">{picked.year ?? 'No year'} · TMDB {picked.id}</span>
        {#if same && current}<span class="t-body-m ink2">Matched now{series ? `. ${numbered(current)}` : ''}</span>
        {:else if was}<span class="t-body-m ink2">In place of {was.title} · TMDB {was.id}</span>{/if}
        {#if preview}<span class="t-body-m ink2" class:dimmed={loading}>{mapped(preview)}</span>{/if}
      </span>
      <Button variant="text" onclick={change}>Change</Button>
    </div>
    {#if series}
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
    {:else if problem}
      <p class="t-body-m error" role="alert">{problem}</p>
    {/if}
    <p class="t-body-m ink2">
      {untouched ? 'Runnel made this match itself. Once you change it, it' : 'A match'} is kept by folder: rescans never undo it, and nothing overwrites
      it.
    </p>
  {:else}
    <FindMatch {item} {token} action="Choose" focus current={was?.id} onchoose={pick} />
  {/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Cancel</Button>
    {#if picked}<Button variant="primary" {busy} disabled={!valid} onclick={match}>{was ? 'Save' : 'Match'}</Button>
    {:else if was}<Button onclick={() => was && pick(was)}>Back</Button>{/if}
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
    outline: none;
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
  @media (max-width: 599px) {
    .chosen {
      flex-wrap: wrap;
    }
    .two {
      flex-basis: 60%;
    }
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
