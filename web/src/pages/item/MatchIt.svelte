<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- "Match it", for an admin on a film or a series without a match: it opens
     Review and match on the item. One that was left unmatched is not on that
     list, so the choice to leave it is forgotten first (docs/04-api.md,
     section 8.4). -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import { api, type Detail } from '../../lib/api.ts'
  import { canMatch } from '../../lib/item.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let { detail, token }: { detail: Detail; token: string } = $props()
  let busy = $state(false)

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
</script>

{#if canMatch(detail) && session.current?.is_admin}<Button {busy} onclick={open}>Match it</Button>{/if}
