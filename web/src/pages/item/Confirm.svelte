<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The question before marking a whole season, series or collection. -->
<script lang="ts">
  import Button from '../../components/Button.svelte'
  import Dialog from '../../components/Dialog.svelte'
  import type { Ask } from '../../lib/item.ts'
  import { snack } from '../../lib/snack.svelte.ts'

  let { ask = $bindable(null) }: { ask: (Ask & { run: () => Promise<unknown> }) | null } = $props()
  let open = $state(false)
  let busy = $state(false)
  let shown = $state<Ask & { run: () => Promise<unknown> }>()

  $effect(() => {
    if (ask) {
      shown = ask
      open = true
    }
  })

  async function yes() {
    if (!shown) return
    busy = true
    try {
      await shown.run()
      open = false
    } catch {
      snack.show("That didn't work. Try again.")
    } finally {
      busy = false
    }
  }
</script>

<Dialog bind:open title={shown?.title ?? ''} onclose={() => (ask = null)}>
  <p class="t-body-l body">{shown?.body}</p>
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Cancel</Button>
    <Button variant="primary" {busy} onclick={yes}>{shown?.yes}</Button>
  {/snippet}
</Dialog>

<style>
  .body {
    margin: 0;
    color: var(--ink-2);
  }
</style>
