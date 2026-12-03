<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The actions of a film's or a home video's page: the main action, drawn
     and disabled until the web player exists (A12), Play from the beginning
     while it is started, My list and the played toggle. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import Icon from '../../components/Icon.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import type { Detail } from '../../lib/api.ts'
  import { check, listAdd, listOn, play, restart } from '../../lib/icons.ts'
  import { left, played } from '../../lib/cards.ts'
  import { mainAction } from '../../lib/item.ts'
  import { setListed, setPlayed } from '../../lib/marks.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let { detail }: { detail: Detail } = $props()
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

<Button variant="primary" disabled><Icon shape={play} size={20} />{mainAction(detail)}</Button>
{#if left(detail)}<IconButton icon={restart} label="Play from the beginning" variant="tonal" disabled />{/if}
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
