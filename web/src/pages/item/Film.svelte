<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A film's page, or a home video's (A4): the backdrop, the title, the
     facts, the actions and the overview; then Cast and crew and the film's
     collection. A home video has its frame at the left instead of a
     backdrop, and nothing that metadata gives. A film without details yet
     has its file's name, a plain tile, and for admins "Match it". -->
<script lang="ts">
  import Head from './Head.svelte'
  import Actions from './Actions.svelte'
  import Backdrop from '../../components/Backdrop.svelte'
  import Art from '../../components/Art.svelte'
  import Button from '../../components/Button.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import Card from '../../components/Card.svelte'
  import PersonCard from '../../components/PersonCard.svelte'
  import Row from '../../components/Row.svelte'
  import FileDetails from '../../components/FileDetails.svelte'
  import { api, type Card as CardT, type Detail } from '../../lib/api.ts'
  import { back } from '../../lib/icons.ts'
  import { chips } from '../../lib/facts.ts'
  import { facts, meta, noPlayer, people } from '../../lib/item.ts'
  import { libraries } from '../../lib/libraries.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'

  let { detail, full, token }: { detail: Detail; full: boolean; token: string } = $props()

  let open = $state(false)
  let version = $state(0)
  let collection = $state<CardT[]>([])

  const video = $derived(detail.type === 'video')
  const away = $derived(libraries.away(detail))
  const bare = $derived(!video && !detail.images?.poster && !detail.images?.backdrop && detail.match?.state !== 'matched' && detail.match?.state !== 'manual')
  const unmatched = $derived(!!detail.match && ['unmatched', 'review', 'ignored'].includes(detail.match.state))
  const note = $derived(away ? 'The disk holding this file is away.' : noPlayer)
  const crew = $derived(full ? people(detail) : [])

  $effect(() => {
    const c = detail.collection
    if (!c || !token) return
    api
      .items(token, { collection: c.id, limit: 100 })
      .then((r) => (collection = r.items))
      .catch(() => {})
  })
</script>

{#if video}
  <div class="bar"><IconButton icon={back} label="Back" onclick={() => here.back()} /></div>
  <div class="video">
    <div class="frame">
      <Art image={detail.images?.thumb} ratio="16 / 9" sizes="(max-width: 1099px) 100vw, 780px" title={detail.title} {away} eager />
    </div>
    <Head title={detail.title} meta={meta(detail)} chips={full ? chips(detail.files ?? [], version) : null} onchips={() => (open = true)} {note} warn={away}>
      {#snippet actions()}<Actions {detail} />{/snippet}
    </Head>
  </div>
{:else if bare}
  <div class="bar"><IconButton icon={back} label="Back" onclick={() => here.back()} /></div>
  <div class="bare">
    <span class="tile"><Art image={undefined} ratio="2 / 3" sizes="200px" title="" {away} /></span>
    <Head title={detail.title} meta={meta(detail)} chips={full ? chips(detail.files ?? [], version) : null} onchips={() => (open = true)} {note} warn={away}>
      {#snippet actions()}
        <Actions {detail} />
        {#if unmatched && session.current?.is_admin}<Button onclick={() => here.go(`/server/review/${detail.id}`)}>Match it</Button>{/if}
      {/snippet}
    </Head>
  </div>
{:else}
  <Backdrop image={detail.images?.backdrop} {away} />
  <div class="over">
    <Head
      title={detail.title}
      meta={meta(detail)}
      stars={detail.rating}
      chips={full ? chips(detail.files ?? [], version) : null}
      onchips={() => (open = true)}
      {note}
      warn={away}
      overview={detail.overview}
      facts={facts(detail)}
    >
      {#snippet actions()}<Actions {detail} />{/snippet}
    </Head>
  </div>
{/if}

{#if crew.length || collection.length > 1}
  <div class="rows">
    {#if crew.length}
      <Row title="Cast and crew" id="row-people">
        {#each crew as c, i (i)}<li><PersonCard credit={c} /></li>{/each}
      </Row>
    {/if}
    {#if detail.collection && collection.length > 1}
      <Row title={detail.collection.title} id="row-collection" all="/item/{detail.collection.id}">
        {#each collection as c, i (c.id)}<li class="poster"><Card card={c} line={[i + 1, c.year].filter(Boolean).join(' · ')} /></li>{/each}
      </Row>
    {/if}
  </div>
{/if}

<FileDetails bind:open bind:version files={full ? (detail.files ?? []) : null} />

<style>
  .over {
    position: relative;
    padding-top: 276px;
  }
  .rows {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 36px;
    margin-top: 56px;
  }
  .poster {
    width: 150px;
    flex: none;
  }
  .bar {
    margin: -8px 0 var(--space-4) -8px;
  }
  .video {
    display: flex;
    gap: 40px;
    align-items: flex-start;
  }
  .frame {
    width: 780px;
    max-width: 100%;
    flex: none;
  }
  .bare {
    display: flex;
    gap: 40px;
    align-items: flex-start;
  }
  .tile {
    width: 200px;
    flex: none;
  }
  @media (max-width: 1099px) {
    .video {
      flex-direction: column;
      gap: var(--space-6);
    }
    .frame {
      width: 100%;
    }
  }
  @media (max-width: 599px) {
    .over {
      padding-top: calc(min(540px, 56vw) - 48px);
    }
    .bare {
      flex-direction: column;
      gap: var(--space-4);
    }
    .tile {
      width: 120px;
    }
  }
</style>
