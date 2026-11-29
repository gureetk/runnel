<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte'
  import Button from '../components/Button.svelte'
  import { here } from '../lib/location.svelte.ts'
</script>

<EmptyState title="Nothing at this address">
  It may have been removed, or the address is not quite right.
  {#snippet action()}<Button onclick={() => here.go('/')}>Go to Home</Button>{/snippet}
</EmptyState>
