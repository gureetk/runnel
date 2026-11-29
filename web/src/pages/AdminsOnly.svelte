<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte'

  let { server }: { server: string } = $props()
</script>

<EmptyState title="Only admins can see this">Ask the person who runs {server}.</EmptyState>
