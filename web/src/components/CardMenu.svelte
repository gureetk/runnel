<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A card's menu, from a right click on it, or the Menu key or Shift+F10
     while it has the focus: the main action and Play from the beginning,
     Mark as played or unplayed, My list, File details, and for an episode
     Go to series. Marking a whole series or collection asks first. -->
<script lang="ts">
  import Menu, { type MenuItem } from './Menu.svelte'
  import FileDetails from './FileDetails.svelte'
  import Confirm from '../pages/item/Confirm.svelte'
  import { api, type Card, type MediaFile } from '../lib/api.ts'
  import { cardTitle, episodeCode, left, played } from '../lib/cards.ts'
  import { ask as asking, mainAction, type Ask } from '../lib/item.ts'
  import { seen, setListed, setPlayed } from '../lib/marks.svelte.ts'
  import { session } from '../lib/session.svelte.ts'
  import { libraries } from '../lib/libraries.svelte.ts'
  import { play } from '../lib/player/go.ts'
  import { snack } from '../lib/snack.svelte.ts'
  import { here } from '../lib/location.svelte.ts'

  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)
  let question = $state<(Ask & { run: () => Promise<unknown> }) | null>(null)
  let open = $state(false)
  let files = $state<MediaFile[] | null>(null)

  function attempt(f: () => Promise<unknown>) {
    f().catch(() => snack.show("That didn't work. Try again."))
  }

  // playWhole plays what a series' or a collection's main action would.
  async function playWhole(c: Card) {
    const t = session.current?.token
    if (!t) return
    const d = await api.item(t, c.id)
    if (d.resume) play(d.resume.id)
    else if (d.items?.length) play(d.items[0].id, { fromStart: true })
    else snack.show('There is nothing to play.')
  }

  function items(c: Card): MenuItem[] {
    const out: MenuItem[] = []
    const done = played(c)
    const name = c.type === 'episode' ? [c.series_title, episodeCode(c)].filter(Boolean).join(' ') : c.title
    const gone = !c.available || libraries.away(c)
    if (c.type === 'movie' || c.type === 'episode' || c.type === 'video') {
      out.push({ label: left(c) ? 'Resume' : 'Play', run: () => play(c.id), disabled: gone })
      if (left(c)) out.push({ label: 'Play from the beginning', run: () => play(c.id, { fromStart: true }), disabled: gone })
      out.push({ label: done ? 'Mark as unplayed' : 'Mark as played', run: () => attempt(() => setPlayed(c.id, !done, name)) })
    } else if (c.type === 'series' || c.type === 'collection') {
      out.push({ label: c.type === 'series' ? 'Play' : mainAction({ ...c, items: [] }).replace(/ .*/, ''), run: () => attempt(() => playWhole(c)), disabled: gone })
      const n = c.type === 'series' ? (c.counts?.episodes ?? 0) : (c.counts?.films ?? 0)
      out.push({
        label: done ? 'Mark as unplayed' : 'Mark as played',
        run: () => (question = { ...asking({ type: c.type as 'series' | 'collection', title: c.title, n }, !done), run: () => setPlayed(c.id, !done, c.title) }),
      })
    }
    if (c.type === 'movie' || c.type === 'series' || c.type === 'video') {
      const on = !!c.listed_at
      out.push({ label: on ? 'Remove from My list' : 'Add to My list', run: () => attempt(() => setListed(c.id, !on)) })
    }
    if (c.type === 'movie' || c.type === 'episode' || c.type === 'video') out.push({ label: 'File details', run: () => details(c.id) })
    if (c.type === 'episode' && c.series_id) out.push({ label: 'Go to series', run: () => here.go(`/item/${c.series_id}`) })
    return out
  }

  async function details(id: number) {
    const t = session.current?.token
    if (!t) return
    files = null
    open = true
    try {
      files = (await api.item(t, id)).files ?? []
    } catch {
      open = false
      snack.show("The file's details could not be loaded.")
    }
  }

  function show(el: HTMLElement, x: number, y: number) {
    const c = seen(Number(el.dataset.id))
    if (!c) return false
    menu = { x, y, items: items(c), label: cardTitle(c), back: el }
    return true
  }

  function context(e: MouseEvent) {
    const el = (e.target as Element | null)?.closest?.<HTMLElement>('[data-card][data-id]')
    if (el && show(el, e.clientX, e.clientY)) e.preventDefault()
  }

  function key(e: KeyboardEvent) {
    if (!(e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey))) return
    const el = (document.activeElement as HTMLElement | null)?.closest?.<HTMLElement>('[data-card][data-id]')
    if (!el) return
    const r = el.getBoundingClientRect()
    if (show(el, r.left + 16, r.top + Math.min(r.height, 120))) e.preventDefault()
  }
</script>

<svelte:document oncontextmenu={context} onkeydown={key} />

{#if menu}
  <Menu {...menu} onclose={() => (menu = null)} />
{/if}
<Confirm bind:ask={question} />
<FileDetails bind:open {files} />
