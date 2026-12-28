<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Home (docs/18-web-interface.md, section 5, Home): one daily pick banner
     chosen by the server (D103), then Continue watching, Next up, Recently
     added, My list, and the libraries. A row with nothing in it is left out. -->
<script lang="ts">
  import { tick, untrack } from 'svelte'
  import LibraryTile from '../components/LibraryTile.svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import PickBanner from '../components/PickBanner.svelte'
  import Card from '../components/Card.svelte'
  import Row from '../components/Row.svelte'
  import SearchField from '../components/SearchField.svelte'
  import { api, type HomePick, type HomeRows } from '../lib/api.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { rememberPick, rememberedPick } from '../lib/pick.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'

  const userId = $derived(session.current?.id ?? 0)
  const token = $derived(session.current?.token ?? '')

  let home = $state<HomeRows | null>(null)
  let pickRes = $state<HomePick | null>(null)
  let loadedFor = $state(0)
  let skip = $state(0)
  let day = $state('')
  let shuffling = $state(false)
  let announcement = $state('')

  let homeSeq = 0
  let pickSeq = 0
  let shuffleSeq = 0
  let lastUserId = 0

  // Nothing carries over when the person is switched: not the pick, not skip,
  // not for a moment.
  const ready = $derived(loadedFor === userId && userId !== 0)
  const activeHome = $derived(ready ? home : null)
  const activePick = $derived(ready ? pickRes : null)
  const activeSkip = $derived(ready ? skip : 0)

  async function fetchPick(t: string, s: number, prevDay: string): Promise<{ res: HomePick | null; skip: number }> {
    const res = await api.homePick(t, s).catch(() => null)
    if (res && prevDay && res.day !== prevDay && s !== 0) {
      const fresh = await api.homePick(t, 0).catch(() => null)
      return { res: fresh ?? res, skip: fresh ? 0 : s }
    }
    return { res, skip: s }
  }

  async function load(forPersonSwitch: boolean) {
    if (!token || !userId) return
    const t = token
    const u = userId
    const hSeq = ++homeSeq
    let curSkip = skip
    let curDay = day
    if (forPersonSwitch) {
      const saved = rememberedPick(u)
      curSkip = saved.skip
      curDay = saved.day
      home = null
      pickRes = null
      skip = curSkip
      day = curDay
      shuffleSeq++
      shuffling = false
      announcement = ''
    }
    const wantPick = forPersonSwitch || !shuffling
    const pSeq = wantPick ? ++pickSeq : 0
    const [h, p] = await Promise.all([
      api.home(t).catch(() => null),
      wantPick ? fetchPick(t, curSkip, curDay) : Promise.resolve(null),
    ])
    if (t !== token || u !== userId) return
    const samePerson = loadedFor === u
    if (hSeq === homeSeq) {
      if (h) home = h
      else if (!samePerson) home = null
    }
    if (p && pSeq === pickSeq) {
      if (p.res) {
        pickRes = p.res
        skip = p.skip
        day = p.res.day
        rememberPick(u, p.res.day, p.skip)
      } else if (!samePerson) {
        pickRes = null
      }
    }
    if (!samePerson && hSeq === homeSeq && (!wantPick || pSeq === pickSeq)) {
      loadedFor = u
    }
  }

  async function shuffle() {
    if (!token || !userId || !activePick?.pick || activePick.count <= 1 || shuffling) return
    const t = token
    const u = userId
    const nextSkip = skip + 1
    const pSeq = ++pickSeq
    const sSeq = ++shuffleSeq
    shuffling = true
    try {
      const p = await fetchPick(t, nextSkip, day)
      if (pSeq !== pickSeq || t !== token || u !== userId) return
      if (p.res) {
        pickRes = p.res
        skip = p.skip
        day = p.res.day
        rememberPick(u, p.res.day, p.skip)
        if (p.res.pick) {
          announcement = ''
          await tick()
          if (pSeq === pickSeq && u === userId) announcement = p.res.pick.item.title
        }
      }
    } finally {
      if (sSeq === shuffleSeq) shuffling = false
    }
  }

  $effect(() => {
    const u = userId
    const t = token
    if (!u || !t) return
    untrack(() => {
      const switched = u !== lastUserId
      lastUserId = u
      void load(switched)
    })
  })

  $effect(() => {
    const again = () => {
      if (document.visibilityState === 'visible') void load(false)
    }
    document.addEventListener('visibilitychange', again)
    return () => document.removeEventListener('visibilitychange', again)
  })
</script>

<div class="top">
  <h1 class="t-headline" tabindex="-1">Home</h1>
  <div class="find"><SearchField oninput={(v) => v && here.go(`/search?q=${encodeURIComponent(v)}`)} /></div>
</div>

{#if libraries.loaded && libraries.list.length === 0}
  {#if session.current?.is_admin}
    <EmptyState title="There are no libraries yet" heading="h2">Add a folder of films or shows as a library.</EmptyState>
  {:else}
    <EmptyState title="No libraries have been shared with you yet" heading="h2">Ask an admin to share one with you.</EmptyState>
  {/if}
{:else if ready}
  <div class="rows">
    {#if activePick?.pick}
      <PickBanner
        pick={activePick.pick}
        skip={activeSkip}
        count={activePick.count}
        {shuffling}
        {announcement}
        onshuffle={shuffle}
      />
    {/if}
    {#if activeHome?.continue.length}
      <Row title="Continue watching" id="row-continue" all="/home/continue">
        {#each activeHome.continue as c (c.id)}<li class="wide"><Card card={c} shape="wide" ctx="continue" /></li>{/each}
      </Row>
    {/if}
    {#if activeHome?.next_up.length}
      <Row title="Next up" id="row-next" all="/home/next-up">
        {#each activeHome.next_up as c (c.id)}<li class="wide"><Card card={c} shape="wide" ctx="next" /></li>{/each}
      </Row>
    {/if}
    {#if activeHome?.recent.length}
      <Row title="Recently added" id="row-recent" all="/home/recent">
        {#each activeHome.recent as c (c.id)}<li class="poster"><Card card={c} ctx="recent" /></li>{/each}
      </Row>
    {/if}
    {#if activeHome?.list.length}
      <Row title="My list" id="row-list" all="/my-list">
        {#each activeHome.list as c (c.id)}<li class="poster"><Card card={c} /></li>{/each}
      </Row>
    {/if}
    {#if libraries.list.length}
      <section aria-labelledby="libraries">
        <h2 class="t-title-m" id="libraries">Libraries</h2>
        <ul class="tiles">
          {#each libraries.list as l (l.id)}<li><LibraryTile library={l} /></li>{/each}
        </ul>
      </section>
    {/if}
  </div>
{/if}

<style>
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
    min-height: 40px;
    margin-bottom: 36px;
  }
  h1 {
    outline: none;
  }
  .rows {
    display: flex;
    flex-direction: column;
    gap: 36px;
  }
  .wide {
    width: 300px;
  }
  .poster {
    width: 150px;
  }
  h2 {
    margin-bottom: var(--space-3);
  }
  .tiles {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4);
  }
  @media (max-width: 599px) {
    .top {
      margin-bottom: var(--space-4);
    }
    .find {
      display: none;
    }
    .rows {
      gap: var(--space-6);
    }
    .wide {
      width: 240px;
    }
    .poster {
      width: 110px;
    }
  }
</style>
