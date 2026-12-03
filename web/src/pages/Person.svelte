<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A person's page, /person/{id}: their photo, their name, what they are
     known for and how many titles here credit them, then those titles with
     the character or the job on each (docs/18-web-interface.md, section 5,
     A person). -->
<script lang="ts">
  import NotFound from './NotFound.svelte'
  import Banner from '../components/Banner.svelte'
  import Card from '../components/Card.svelte'
  import Icon from '../components/Icon.svelte'
  import IconButton from '../components/IconButton.svelte'
  import { api, ApiError, img, srcset, type Card as CardT, type PersonDetail } from '../lib/api.ts'
  import { arrows } from '../lib/arrows.ts'
  import { back, person as personIcon } from '../lib/icons.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { pageName } from '../lib/title.svelte.ts'
  import { count } from '../lib/words.ts'

  let { id }: { id: number } = $props()
  const token = $derived(session.current?.token ?? '')
  let who = $state<PersonDetail | null>(null)
  let titles = $state<CardT[] | null>(null)
  let missing = $state(false)
  let failed = $state(false)
  let photoFailed = $state(false)

  function load() {
    failed = false
    api
      .person(token, id)
      .then((p) => (who = p))
      .catch((e) => (e instanceof ApiError && e.status === 404 ? (missing = true) : (failed = true)))
    api
      .items(token, { person: id, limit: 1000 })
      .then((r) => (titles = r.items))
      .catch(() => {})
  }

  $effect(() => {
    if (token) load()
  })

  // A title's second line is the person's credit on it: the character,
  // with a series' episodes, or the job.
  function credit(c: CardT): string {
    const k = c.credit
    if (!k) return c.year ? String(c.year) : ''
    return [k.role, k.episodes ? count(k.episodes, 'episode', 'episodes') : null].filter(Boolean).join(' · ')
  }

  const known = $derived(
    who ? [who.department, `${count(who.titles, 'title', 'titles')} in this library`].filter(Boolean).join(' · ') : '',
  )

  $effect(() => {
    pageName.text = who?.name ?? ''
  })
</script>

{#if missing}
  <NotFound />
{:else if failed}
  <Banner kind="error" action="Try again" onaction={load}>This person could not be loaded.</Banner>
{:else if who}
  <div class="bar"><IconButton icon={back} label="Back" onclick={() => here.back()} /></div>
  <div class="who">
    <span class="photo" style:--ph={who.image?.color ?? undefined}>
      {#if who.image && !photoFailed}
        <img src={img(who.image, 420)} srcset={srcset(who.image)} sizes="220px" alt="" onerror={() => (photoFailed = true)} />
      {:else}
        <span class="none"><Icon shape={personIcon} size={88} /></span>
      {/if}
    </span>
    <div class="name">
      <h1 class="t-display" tabindex="-1">{who.name}</h1>
      <p class="t-body-l ink2">{known}</p>
    </div>
  </div>
  {#if titles?.length}
    <section aria-labelledby="titles-h">
      <h2 id="titles-h" class="t-title-m">In this library</h2>
      <ul class="grid" use:arrows={{ grid: true }}>
        {#each titles as c (c.id)}<li><Card card={c} line={credit(c)} /></li>{/each}
      </ul>
    </section>
  {/if}
{/if}

<style>
  .bar {
    margin: -8px 0 var(--space-4) -8px;
  }
  .who {
    display: flex;
    gap: 40px;
    align-items: flex-end;
    margin-bottom: 48px;
  }
  .photo {
    position: relative;
    display: block;
    width: 220px;
    aspect-ratio: 3 / 4;
    flex: none;
    border-radius: var(--radius-m);
    background: var(--ph, var(--surface-3));
    overflow: hidden;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .none {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-3);
    color: var(--ink-2);
  }
  .name {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 0;
  }
  h1 {
    margin: 0;
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
  }
  h2 {
    margin: 0 0 var(--space-4);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 28px 20px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  @media (max-width: 599px) {
    .who {
      flex-direction: column;
      align-items: flex-start;
      gap: var(--space-4);
    }
    .photo {
      width: 140px;
    }
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 10px;
    }
  }
</style>
