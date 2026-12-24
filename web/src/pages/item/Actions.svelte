<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The actions of a film's or a home video's page: the main action, Play
     from the beginning while it is started, the versions when there are
     several, My list and the played toggle. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import Menu, { type MenuItem } from '../../components/Menu.svelte'
  import type { Detail } from '../../lib/api.ts'
  import { check, listAdd, listOn, play as playIcon, restart, versions as versionsIcon } from '../../lib/icons.ts'
  import { versionName, versions } from '../../lib/facts.ts'
  import { libraries } from '../../lib/libraries.svelte.ts'
  import { play } from '../../lib/player/go.ts'
  import { left, played } from '../../lib/cards.ts'
  import { mainAction } from '../../lib/item.ts'
  import { setListed, setPlayed } from '../../lib/marks.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let { detail }: { detail: Detail } = $props()
  const gone = $derived(!detail.available || libraries.away(detail))
  const several = $derived(versions(detail.files ?? []))
  let menu = $state<{ x: number; y: number; items: MenuItem[]; label: string; back: HTMLElement } | null>(null)

  // choose opens the menu of versions under its button.
  function choose(e: MouseEvent) {
    const b = e.currentTarget as HTMLElement
    const r = b.getBoundingClientRect()
    menu = {
      x: r.left,
      y: r.bottom + 4,
      back: b,
      label: 'Versions',
      items: several.map((v, i) => ({
        label: [versionName(v, i), v.line].filter(Boolean).join(' · '),
        run: () => play(detail.id, { file: v.files[0].id }),
        disabled: !v.files.every((f) => f.available),
      })),
    }
  }
  let busy = $state<'list' | 'played' | null>(null)
  const done = $derived(played(detail))
  const listed = $derived(!!detail.listed_at)

  async function run(what: 'list' | 'played', f: () => Promise<unknown>) {
    busy = what
    try {
      await f()
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      busy = null
    }
  }
</script>

<Button variant="primary" disabled={gone} onclick={() => play(detail.id)}><Icon shape={playIcon} size={20} />{mainAction(detail)}</Button>
{#if left(detail)}<IconButton icon={restart} label="Play from the beginning" variant="tonal" disabled={gone} onclick={() => play(detail.id, { fromStart: true })} />{/if}
{#if several.length > 1}<IconButton icon={versionsIcon} label="Play another version" variant="tonal" disabled={gone} onclick={choose} />{/if}
<IconButton
  icon={listed ? listOn : listAdd}
  label={listed ? 'On My list' : 'Add to My list'}
  variant="tonal"
  pressed={listed}
  busy={busy === 'list'}
  onclick={() => run('list', () => setListed(detail.id, !listed))}
/>
<IconButton
  icon={check}
  label="Mark as played"
  variant="tonal"
  pressed={done}
  busy={busy === 'played'}
  onclick={() => run('played', () => setPlayed(detail.id, !done, detail.title))}
/>

{#if menu}
  <Menu {...menu} onclose={() => (menu = null)} />
{/if}
