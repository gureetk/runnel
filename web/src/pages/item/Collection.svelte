<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A collection's page: its backdrop, "Collection", its title, how many
     films and which years, its main action and Mark the collection as
     played, its overview, then its films in order (D33). -->
<script lang="ts">
  import Head from './Head.svelte'
  import Confirm from './Confirm.svelte'
  import Backdrop from '../../components/Backdrop.svelte'
  import Button from '../../components/Button.svelte'
  import Card from '../../components/Card.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import type { Detail } from '../../lib/api.ts'
  import { arrows } from '../../lib/arrows.ts'
  import { check, collection, play } from '../../lib/icons.ts'
  import { collectionLine, ask as asking, mainAction, type Ask } from '../../lib/item.ts'
  import { setPlayed } from '../../lib/marks.svelte.ts'
  import { play as playItem } from '../../lib/player/go.ts'

  let { detail }: { detail: Detail; full: boolean; token: string } = $props()
  let question = $state<(Ask & { run: () => Promise<unknown> }) | null>(null)
  const films = $derived(detail.items ?? [])
  const done = $derived(films.length > 0 && films.every((f) => f.state?.played))

  // The first film in order that is not played, or the first from its start.
  function start() {
    if (detail.resume) playItem(detail.resume.id)
    else if (films.length) playItem(films[0].id, { fromStart: true })
  }
</script>

<Backdrop image={detail.images?.backdrop} height={440} />
<div class="over">
  <Head title={detail.title} meta={collectionLine(detail)} overview={detail.overview}>
    {#snippet eyebrow()}<span class="eyebrow t-body-m"><Icon shape={collection} size={20} />Collection</span>{/snippet}
    {#snippet actions()}
      <Button variant="primary" disabled={!detail.available || !films.length} onclick={start}><Icon shape={play} size={20} />{mainAction(detail)}</Button>
      <IconButton
        icon={check}
        label="Mark the collection as played"
        variant="tonal"
        pressed={done}
        disabled={!films.length}
        onclick={() => (question = { ...asking({ type: 'collection', title: detail.title, n: films.length }, !done), run: () => setPlayed(detail.id, !done, detail.title) })}
      />
    {/snippet}
  </Head>

  {#if films.length}
    <section class="films" aria-labelledby="films-h">
      <h2 id="films-h" class="t-title-m">Films, in order</h2>
      <ul class="grid" use:arrows={{ grid: true }}>
        {#each films as f, i (f.id)}<li><Card card={f} line={[i + 1, f.year].filter(Boolean).join(' · ')} sizes="180px" /></li>{/each}
      </ul>
    </section>
  {/if}
</div>
<Confirm bind:ask={question} />

<style>
  .over {
    position: relative;
    padding-top: 196px;
  }
  .eyebrow {
    display: inline-flex;
    gap: var(--space-2);
    align-items: center;
    color: var(--ink-2);
  }
  .films {
    margin-top: 56px;
  }
  h2 {
    margin: 0 0 var(--space-4);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, 180px);
    gap: 28px 20px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  @media (max-width: 599px) {
    .over {
      padding-top: calc(min(440px, 56vw) - 48px);
    }
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 12px;
    }
  }
</style>
