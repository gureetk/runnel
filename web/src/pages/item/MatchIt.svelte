<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- What an admin does about a film's or a series' match, from its page.
     "Match it", without one, opens Review and match on the item. One that
     was left unmatched is not on that list, so the choice to leave it is
     forgotten first (docs/04-api.md, section 8.4). "Change match", with
     one, opens the match dialog here, on the match it has. -->
<script lang="ts">
  import { onDestroy } from 'svelte'
  import Button from '../../components/Button.svelte'
  import MatchDialog from '../admin/MatchDialog.svelte'
  import { api, type Detail, type MatchNow } from '../../lib/api.ts'
  import { canChange, canMatch } from '../../lib/item.ts'
  import { marks } from '../../lib/marks.svelte.ts'
  import { choiceOf } from '../../lib/reviewadmin.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let { detail, token }: { detail: Detail; token: string } = $props()
  let busy = $state(false)
  let current = $state<MatchNow | null>(null)
  let changing = $state(false)
  const type = $derived(detail.type === 'movie' || detail.type === 'series' ? detail.type : null)

  async function open() {
    if (busy) return
    busy = true
    const id = detail.id
    try {
      if (detail.match?.state === 'ignored') await api.forgetMatch(token, id)
      here.go(`/server/review/${id}`)
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      busy = false
    }
  }

  async function change() {
    if (busy) return
    busy = true
    try {
      current = await api.matchNow(token, detail.id)
      changing = true
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      busy = false
    }
  }

  // The folder is built again and its details are fetched in the
  // background, so the page asks again a few times while it is open.
  let waiting: ReturnType<typeof setTimeout>[] = []
  const stop = () => waiting.forEach(clearTimeout)
  onDestroy(stop)
  function changed(label: string) {
    snack.show(label)
    stop()
    waiting = [0, 1, 3, 6, 12, 25].map((s) => setTimeout(() => marks.changed++, s * 1000))
  }
</script>

{#if type && session.current?.is_admin}
  {#if canMatch(detail)}
    <Button {busy} onclick={open}>Match it</Button>
  {:else if canChange(detail)}
    <!-- Until the detail says what the match is, the button is there and
         waits, so that nothing moves when it arrives (D36). It is not
         disabled while it asks: it would lose the focus, which comes back
         to it when the dialog closes. -->
    <Button disabled={!detail.match} onclick={change}>Change match</Button>
    <MatchDialog
      bind:open={changing}
      item={{ id: detail.id, type, title: detail.title }}
      choice={current && choiceOf(current)}
      {current}
      find
      {token}
      onmatched={changed}
    />
  {/if}
{/if}
